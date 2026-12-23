# Backend Toko

Go API for the store application. Supabase Auth issues user JWTs; the API verifies each JWT with Supabase Auth and loads the user's assigned store role from `public.store_user_profiles`. Role authorization is enforced in both the API and the stock workflow RPCs.

## API routes

| Method | Route | Access |
| --- | --- | --- |
| `GET` | `/`, `/health`, `/api/v1/health` | Public health check |
| `GET` | `/api/v1/me` | Any active store user; returns role and display name |
| `GET`, `POST`, `DELETE` | `/api/v1/products` | Read: all roles; catalog changes: cashier or packer; manager is read-only |
| `GET` | `/api/v1/sales` | Cashier or manager |
| `POST` | `/api/v1/sales` | Cashier |
| `DELETE` | `/api/v1/sales/<sale_id>` | Cashier |
| `GET` | `/api/v1/receipts` | Packer or manager |
| `POST` | `/api/v1/receipts` | Packer; requires `stock_request_id` for an approved request |
| `DELETE` | `/api/v1/receipts/<receipt_id>` | Packer |
| `GET`, `POST` | `/api/v1/stock-requests` | Read: all roles (cashiers see their own); create: cashier |
| `POST` | `/api/v1/stock-requests/<request_id>/submit` | Packer submits a cashier request to the manager |
| `POST` | `/api/v1/stock-requests/<request_id>/decision` | Manager; body uses `decision: APPROVE` or `REJECT`, optional `note` |
| `POST` | `/api/v1/stock-requests/<request_id>/receive` | Packer records an approved delivery; stock changes in the same DB transaction |

All protected routes require `Authorization: Bearer <Supabase access_token>`. The app must sign in with Supabase Auth first and pass that user's access token to the API. The previous shared `APP_API_TOKEN` is no longer used by these routes.

### Restock workflow

1. A cashier creates a request with `request_id` and `items` (`sku`, `quantity`). Status starts as `REQUESTED`.
2. A packer submits it. Status becomes `PENDING_APPROVAL`.
3. A manager approves or rejects it. Approval copies requested quantities into approved quantities; it does not change stock.
4. A packer records delivered quantities and unit costs. The API verifies the approved limit, creates the receipt and batch, increases stock, and updates the request to `PARTIALLY_RECEIVED` or `RECEIVED` atomically.

Each received shipment gets a `batch_no` on its receipt. Existing transaction rows remain valid; actor and request fields are nullable for legacy data.

## Supabase setup

Apply the migration in `supabase/migrations/20261223120000_store_roles_and_restock_requests.sql` to the store project before deploying this API version. Create users in Supabase Auth, then assign each account a profile in the SQL Editor. Example:

```sql
insert into public.store_user_profiles (user_id, display_name, role)
select id, 'Nama Kasir', 'cashier'
from auth.users
where email = 'kasir@example.com';
```

Use `packer` and `manager` for the other role values. Store roles must be assigned by an administrator; they are not read from user-editable metadata. New users without an active profile cannot use the API.

## Vercel environment

- `SUPABASE_URL`: project URL.
- `SUPABASE_SECRET_KEY`: backend-only Supabase secret key used for database operations.
- `SUPABASE_PUBLISHABLE_KEY`: project publishable key used for Supabase Auth token verification. If absent, the server falls back to `SUPABASE_ANON_KEY`, then `SUPABASE_SECRET_KEY`.

Never place `SUPABASE_SECRET_KEY` in Apps Script HTML or a browser. Do not deploy this backend version until the Apps Script UI is updated to sign in and send the user's JWT.

## Local build

Set the required environment variables, then run:

```powershell
go run .
```
