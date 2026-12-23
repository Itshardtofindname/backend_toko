-- Store account roles and the cashier → packer → manager restock workflow.
-- Existing transactions remain intact; actor columns are nullable for legacy rows.

create table if not exists public.store_user_profiles (
  user_id uuid primary key references auth.users(id) on delete cascade,
  display_name text not null check (length(trim(display_name)) between 1 and 120),
  role text not null check (role in ('cashier', 'packer', 'manager')),
  is_active boolean not null default true,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

alter table public.store_user_profiles enable row level security;
revoke all on public.store_user_profiles from anon, authenticated;
grant all on public.store_user_profiles to service_role;

comment on table public.store_user_profiles is
  'Store roles assigned by an administrator; never trust user-editable auth metadata for authorization.';

alter table public.sales
  add column if not exists created_by uuid references public.store_user_profiles(user_id);

alter table public.stock_receipts
  add column if not exists created_by uuid references public.store_user_profiles(user_id),
  add column if not exists request_id uuid,
  add column if not exists batch_no text;

create unique index if not exists stock_receipts_batch_no_key
  on public.stock_receipts(batch_no) where batch_no is not null;

create table if not exists public.stock_requests (
  request_id uuid primary key,
  request_no text not null unique,
  status text not null default 'REQUESTED'
    check (status in ('REQUESTED', 'PENDING_APPROVAL', 'APPROVED', 'REJECTED', 'PARTIALLY_RECEIVED', 'RECEIVED', 'CANCELLED')),
  cashier_id uuid not null references public.store_user_profiles(user_id),
  packer_id uuid references public.store_user_profiles(user_id),
  submitted_at timestamptz,
  decided_by uuid references public.store_user_profiles(user_id),
  decided_at timestamptz,
  decision_note text,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create table if not exists public.stock_request_items (
  request_item_id uuid primary key,
  request_id uuid not null references public.stock_requests(request_id) on delete cascade,
  product_id bigint not null references public.products(product_id),
  sku text not null,
  product_name text not null,
  requested_quantity integer not null check (requested_quantity > 0),
  approved_quantity integer check (approved_quantity is null or approved_quantity > 0),
  received_quantity integer not null default 0 check (received_quantity >= 0),
  created_at timestamptz not null default now(),
  unique (request_id, product_id)
);

create index if not exists stock_requests_status_created_idx
  on public.stock_requests(status, created_at desc);
create index if not exists stock_requests_cashier_created_idx
  on public.stock_requests(cashier_id, created_at desc);
create index if not exists stock_request_items_request_idx
  on public.stock_request_items(request_id);

do $$
begin
  if not exists (
    select 1 from pg_constraint where conname = 'stock_receipts_request_id_fkey'
      and conrelid = 'public.stock_receipts'::regclass
  ) then
    alter table public.stock_receipts add constraint stock_receipts_request_id_fkey
      foreign key (request_id) references public.stock_requests(request_id);
  end if;
end;
$$;

alter table public.stock_requests enable row level security;
alter table public.stock_request_items enable row level security;
revoke all on public.stock_requests, public.stock_request_items from anon, authenticated;
grant all on public.stock_requests, public.stock_request_items to service_role;

comment on column public.stock_receipts.batch_no is
  'Batch identifier for an actual received shipment; one receipt may contain multiple SKUs.';
comment on column public.stock_receipts.request_id is
  'Approved stock request fulfilled by this receipt, when applicable.';

create or replace function public.create_stock_request(
  p_request_id uuid, p_request_no text, p_actor_id uuid, p_items jsonb
) returns jsonb language plpgsql as $$
declare
  v_role text;
  v_item jsonb;
  v_inserted integer := 0;
begin
  select role into v_role from public.store_user_profiles
    where user_id = p_actor_id and is_active for share;
  if v_role is distinct from 'cashier' then raise exception 'Only an active cashier can create a stock request'; end if;
  if p_request_id is null or p_request_no is null or jsonb_typeof(p_items) is distinct from 'array'
     or jsonb_array_length(p_items) < 1 or jsonb_array_length(p_items) > 50 then
    raise exception 'Invalid stock request';
  end if;
  insert into public.stock_requests(request_id, request_no, cashier_id, status)
    values (p_request_id, p_request_no, p_actor_id, 'REQUESTED') on conflict (request_id) do nothing;
  get diagnostics v_inserted = row_count;
  if v_inserted = 0 then
    if exists(select 1 from public.stock_requests where request_id=p_request_id and cashier_id=p_actor_id) then
      return jsonb_build_object('request_id',p_request_id,'duplicate',true);
    end if;
    raise exception 'Request ID already belongs to another transaction';
  end if;
  for v_item in select value from jsonb_array_elements(p_items) loop
    insert into public.stock_request_items(
      request_item_id, request_id, product_id, sku, product_name, requested_quantity
    ) values (
      (v_item->>'request_item_id')::uuid, p_request_id, (v_item->>'product_id')::bigint,
      v_item->>'sku', v_item->>'product_name', (v_item->>'requested_quantity')::integer
    );
  end loop;
  return jsonb_build_object('request_id',p_request_id,'status','REQUESTED','duplicate',false);
end;
$$;

create or replace function public.submit_stock_request(p_request_id uuid, p_actor_id uuid)
returns jsonb language plpgsql as $$
declare
  v_role text;
  v_status text;
begin
  select role into v_role from public.store_user_profiles where user_id=p_actor_id and is_active;
  if v_role is distinct from 'packer' then raise exception 'Only an active packer can submit a stock request'; end if;
  update public.stock_requests set status='PENDING_APPROVAL', packer_id=p_actor_id,
    submitted_at=now(), updated_at=now()
  where request_id=p_request_id and status='REQUESTED'
  returning status into v_status;
  if v_status is null then raise exception 'Stock request is not in REQUESTED status'; end if;
  return jsonb_build_object('request_id',p_request_id,'status',v_status);
end;
$$;

create or replace function public.decide_stock_request(
  p_request_id uuid, p_actor_id uuid, p_approved boolean, p_note text default null
) returns jsonb language plpgsql as $$
declare
  v_role text;
  v_status text := case when p_approved then 'APPROVED' else 'REJECTED' end;
begin
  select role into v_role from public.store_user_profiles where user_id=p_actor_id and is_active;
  if v_role is distinct from 'manager' then raise exception 'Only an active manager can decide a stock request'; end if;
  if length(coalesce(p_note,'')) > 500 then raise exception 'Decision note is too long'; end if;
  update public.stock_requests set status=v_status, decided_by=p_actor_id, decided_at=now(),
    decision_note=nullif(trim(p_note),''), updated_at=now()
  where request_id=p_request_id and status='PENDING_APPROVAL';
  if not found then raise exception 'Stock request is not awaiting approval'; end if;
  if p_approved then
    update public.stock_request_items set approved_quantity=requested_quantity where request_id=p_request_id;
  end if;
  return jsonb_build_object('request_id',p_request_id,'status',v_status);
end;
$$;

create or replace function public.receive_stock_request(
  p_request_id uuid, p_actor_id uuid, p_receipt jsonb
) returns jsonb language plpgsql as $$
declare
  v_role text;
  v_status text;
  v_existing_request uuid;
  v_item jsonb;
  v_item_count integer;
  v_unique_items integer;
begin
  select role into v_role from public.store_user_profiles where user_id=p_actor_id and is_active;
  if v_role is distinct from 'packer' then raise exception 'Only an active packer can record received stock'; end if;
  if p_receipt->>'receipt_id' is null or p_receipt->>'batch_no' is null
     or jsonb_typeof(p_receipt->'items') is distinct from 'array' then
    raise exception 'Invalid receipt for stock request';
  end if;
  select request_id into v_existing_request from public.stock_receipts
    where receipt_id=(p_receipt->>'receipt_id')::uuid;
  if found then
    if v_existing_request=p_request_id then
      return jsonb_build_object('request_id',p_request_id,'receipt_id',p_receipt->>'receipt_id','duplicate',true);
    end if;
    raise exception 'Receipt ID already exists';
  end if;
  select status into v_status from public.stock_requests where request_id=p_request_id for update;
  if v_status is null or v_status not in ('APPROVED','PARTIALLY_RECEIVED') then
    raise exception 'Only approved stock requests can be received';
  end if;
  select count(*) into v_item_count from jsonb_array_elements(p_receipt->'items');
  if v_item_count < 1 then raise exception 'Receipt must contain at least one item'; end if;
  select count(distinct value->>'sku') into v_unique_items from jsonb_array_elements(p_receipt->'items');
  if v_item_count <> v_unique_items then raise exception 'Receipt must contain each SKU only once'; end if;
  for v_item in select value from jsonb_array_elements(p_receipt->'items') loop
    if not exists (
      select 1 from public.stock_request_items i
      where i.request_id=p_request_id and i.sku=v_item->>'sku'
        and i.received_quantity + (v_item->>'quantity')::integer <= i.approved_quantity
    ) then raise exception 'Received quantity exceeds approved request for SKU %',v_item->>'sku'; end if;
  end loop;
  if exists(select 1 from jsonb_array_elements(p_receipt->'items') x
    where not exists(select 1 from public.stock_request_items i
      where i.request_id=p_request_id and i.sku=x.value->>'sku')) then
    raise exception 'Receipt contains an SKU not present in the approved request';
  end if;

  perform public.apply_stock_receipt(p_receipt);
  update public.stock_receipts set request_id=p_request_id, batch_no=p_receipt->>'batch_no', created_by=p_actor_id
    where receipt_id=(p_receipt->>'receipt_id')::uuid;
  update public.stock_request_items i set received_quantity=i.received_quantity + x.quantity
  from (select value->>'sku' as sku, sum((value->>'quantity')::integer)::integer as quantity
        from jsonb_array_elements(p_receipt->'items') group by value->>'sku') x
  where i.request_id=p_request_id and i.sku=x.sku;
  if exists(select 1 from public.stock_request_items where request_id=p_request_id and received_quantity < approved_quantity) then
    v_status := 'PARTIALLY_RECEIVED';
  else
    v_status := 'RECEIVED';
  end if;
  update public.stock_requests set status=v_status, packer_id=p_actor_id, updated_at=now()
    where request_id=p_request_id;
  return jsonb_build_object('request_id',p_request_id,'receipt_id',p_receipt->>'receipt_id','status',v_status,'duplicate',false);
end;
$$;

create or replace function public.apply_sale_transaction_for_user(p_payload jsonb, p_actor_id uuid)
returns jsonb language plpgsql as $$
declare
  v_role text;
  v_result jsonb;
begin
  select role into v_role from public.store_user_profiles where user_id=p_actor_id and is_active;
  if v_role is distinct from 'cashier' then raise exception 'Only an active cashier can record a sale'; end if;
  v_result := public.apply_sale_transaction(p_payload);
  update public.sales set created_by=p_actor_id where sale_id=(p_payload->>'sale_id')::uuid;
  return v_result;
end;
$$;

create or replace function public.cancel_stock_receipt_for_user(p_payload jsonb, p_actor_id uuid)
returns jsonb language plpgsql as $$
declare
  v_role text;
  v_request_id uuid;
  v_status text;
  v_item jsonb;
  v_result jsonb;
begin
  select role into v_role from public.store_user_profiles where user_id=p_actor_id and is_active;
  if v_role is distinct from 'packer' then raise exception 'Only an active packer can cancel a receipt'; end if;
  select request_id, status into v_request_id, v_status from public.stock_receipts
    where receipt_id=(p_payload->>'receipt_id')::uuid for update;
  if not found then raise exception 'Receipt was not found'; end if;
  if v_status='CANCELLED' then return jsonb_build_object('receipt_id',p_payload->>'receipt_id','duplicate',true); end if;
  if v_request_id is not null then
    for v_item in select value from jsonb_array_elements(p_payload->'receipt_items') loop
      if not exists(select 1 from public.stock_request_items i where i.request_id=v_request_id
          and i.sku=v_item->>'sku' and i.received_quantity >= (v_item->>'quantity')::integer) then
        raise exception 'Receipt quantity does not match the stock request';
      end if;
    end loop;
  end if;
  v_result := public.apply_stock_receipt(p_payload);
  if v_request_id is not null then
    update public.stock_request_items i set received_quantity=i.received_quantity-x.quantity
    from (select value->>'sku' as sku, sum((value->>'quantity')::integer)::integer as quantity
      from jsonb_array_elements(p_payload->'receipt_items') group by value->>'sku') x
    where i.request_id=v_request_id and i.sku=x.sku;
    if not exists(select 1 from public.stock_request_items where request_id=v_request_id and received_quantity>0) then
      update public.stock_requests set status='APPROVED', updated_at=now() where request_id=v_request_id;
    else
      update public.stock_requests set status='PARTIALLY_RECEIVED', updated_at=now() where request_id=v_request_id;
    end if;
  end if;
  return v_result;
end;
$$;

revoke all on function public.create_stock_request(uuid,text,uuid,jsonb) from public, anon, authenticated;
revoke all on function public.submit_stock_request(uuid,uuid) from public, anon, authenticated;
revoke all on function public.decide_stock_request(uuid,uuid,boolean,text) from public, anon, authenticated;
revoke all on function public.receive_stock_request(uuid,uuid,jsonb) from public, anon, authenticated;
revoke all on function public.apply_sale_transaction_for_user(jsonb,uuid) from public, anon, authenticated;
revoke all on function public.cancel_stock_receipt_for_user(jsonb,uuid) from public, anon, authenticated;
grant execute on function public.create_stock_request(uuid,text,uuid,jsonb) to service_role;
grant execute on function public.submit_stock_request(uuid,uuid) to service_role;
grant execute on function public.decide_stock_request(uuid,uuid,boolean,text) to service_role;
grant execute on function public.receive_stock_request(uuid,uuid,jsonb) to service_role;
grant execute on function public.apply_sale_transaction_for_user(jsonb,uuid) to service_role;
grant execute on function public.cancel_stock_receipt_for_user(jsonb,uuid) to service_role;

