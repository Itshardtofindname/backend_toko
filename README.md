# Backend Toko

Backend Go untuk API produk toko. Vercel menjalankan server Go dari `main.go` dan mengirim request ke handler HTTP; Apps Script memanggil API ini untuk sinkronisasi CRUD produk.

## Routes

| Method | Route | Auth |
| --- | --- | --- |
| `GET` | `/` atau `/health` | Tidak |
| `GET` | `/api/v1` atau `/api/v1/health` | Tidak |
| `GET` | `/api/v1/products` | Bearer token |
| `POST` | `/api/v1/products` | Bearer token |
| `DELETE` | `/api/v1/products?id=<product_id>` atau `?sku=<sku>` | Bearer token; archives the product with `is_active=false` |
| `GET`, `POST` | `/api/v1/receipts` | Bearer token |
| `DELETE` | `/api/v1/receipts/<receipt_id>` | Bearer token |
| `GET`, `POST` | `/api/v1/sales` | Bearer token |
| `DELETE` | `/api/v1/sales/<sale_id>` | Bearer token |

Request upsert menerima JSON `sku`, `name`, `category_id`, `price`, `stock`, dan `average_cost`; `id` boleh disertakan untuk mengubah produk berdasarkan `product_id`. Respons sukses POST berbentuk `{ "product": { ... } }`.

Receipt dan sale ditulis lewat RPC database supaya header/detail transaksi serta perubahan stok berjalan dalam satu transaksi Supabase. SQL `apply_sale_transaction` harus sudah diterapkan sebelum route sales dipakai.

## Environment variables

Atur di Vercel Project Settings → Environment Variables:

- `APP_API_TOKEN`: token acak panjang yang sama dengan `BACKEND_API_TOKEN` di Apps Script Script Properties.
- `SUPABASE_URL`: URL project Supabase.
- `SUPABASE_SECRET_KEY`: secret key Supabase yang hanya dipakai di backend.

Jangan commit nilai secret ke repo. Untuk lokal, set ketiga variabel di environment sebelum `go run .`.
