# CLAUDE.md — ForgeCommerce

> A proprietary e-commerce platform for EU small businesses and manufacturers.
> Built with Go (API + Admin), Nuxt 3 (Storefront), PostgreSQL, Stripe, and Playwright.
> EU-first: full VAT support, country restrictions, VIES validation, B2B reverse charge.

---

## Quick Commands

```bash
# Development
go run ./cmd/server               # Start API (8080) + Admin (8081)
templ generate                    # Regenerate templ templates (required after .templ changes)
sqlc generate                     # Regenerate Go from SQL queries (after changing queries/*.sql)

# Testing
go test ./...                     # All tests (~955 across 17+ packages, uses testcontainers)
go test ./internal/services/...   # Service tests only
go test -run TestName ./pkg/...   # Single test

# Build & Deploy (K8s)
docker build -t forgecommerce-api:latest -f Dockerfile .
docker tag forgecommerce-api:latest localhost:5000/forgecommerce-api:latest
docker push localhost:5000/forgecommerce-api:latest
kubectl rollout restart deployment/api -n yaaiecomm
kubectl rollout status deployment/api -n yaaiecomm

# Utilities
go run ./cmd/migrate              # Run database migrations manually
go run ./cmd/seed-admin           # Seed admin user
```

**Gotchas:**
- Always run `templ generate` before `docker build` — the Dockerfile also runs it, but local `go build` needs it first.
- `sqlc generate` must be run from the `api/` directory (where `sqlc.yaml` lives).
- K8s namespace is `yaaiecomm`, deployments are `api` and `storefront`, secret is `forgecommerce-env`.

---

## Project Identity

- **Name**: ForgeCommerce (working title)
- **License**: Proprietary. All rights reserved. Not open source.
- **Purpose**: End-to-end e-commerce for EU small businesses, with first-class support for small manufacturers who manage raw materials, production, and finished goods inventory.
- **Primary Market**: European Union — EU-first with proper VAT handling, country-based shipping, B2B reverse charge.

---

## Architecture

| Component | Technology | Role |
|-----------|-----------|------|
| **API Server** | Go (chi/net/http) | All business logic, REST API, admin HTML rendering |
| **Admin Panel** | Go (templ) + HTMX + Alpine.js | Server-rendered admin with dynamic interactions |
| **Storefront** | Nuxt 3 (Vue 3, SSR) | Customer-facing store consuming the Go API |
| **Database** | PostgreSQL 16+ | Single database. No ORM — sqlc + pgx |
| **Payments** | Stripe (Checkout) | Payment processing, webhook-driven |
| **VAT Engine** | Go service + scheduled sync | Rate management, calculation, VIES validation |
| **Media** | S3-compatible (CEPH) + local fallback | Product images (public bucket), exports/invoices (private bucket) |
| **AI Copilot** | Multi-provider (OpenAI, Anthropic, Gemini, Mistral) | SEO/description generation in admin |

Dual-port server: API on `:8080`, Admin on `:8081`.

Storage uses a `storage.Storage` interface with Local and S3 backends. Two buckets: public (served via CDN URL) and private (pre-signed URLs). When `MEDIA_STORAGE=s3`, the Go server does NOT serve `/media/`.

---

## Project Structure

```
forgecommerce/
├── CLAUDE.md, ROADMAP.md
├── docker-compose.yml, docker-compose.test.yml
├── api/
│   ├── cmd/server/main.go
│   ├── internal/
│   │   ├── config/
│   │   ├── database/ (migrations/, queries/, gen/)
│   │   ├── ai/                # AI copilot: registry, providers, service, prompts
│   │   ├── auth/
│   │   ├── handlers/ (api/, admin/)
│   │   ├── middleware/
│   │   ├── models/
│   │   ├── services/          # product, variant, attribute, category, bom, order,
│   │   │                      # cart, discount, shipping, rawmaterial, production,
│   │   │                      # media, webhook, report, globalattr, customer, revision
│   │   ├── vat/               # VAT engine: rates sync, calculation, VIES client
│   │   ├── stripe/
│   │   ├── shipping/
│   │   ├── discount/
│   │   ├── reports/
│   │   └── webhook/
│   ├── templates/ (layouts/, admin/, components/)
│   ├── static/ (css/, js/, img/)
│   ├── go.mod, sqlc.yaml, Dockerfile
├── storefront/ (Nuxt 3: pages/, components/, composables/, stores/)
├── tests/ (playwright: e2e/, fixtures/, helpers/)
├── scripts/ (seed.sql, migrate.sh, generate.sh)
└── docs/ (api.md, admin.md, vat-model.md, attributes-variants.md, deployment.md)
```

---

## EU VAT System

VAT support is **optional but comprehensive**. Disable VAT for non-VAT-registered businesses; enable for full EU compliance.

### VAT Rate Types

| Rate Type | Description |
|-----------|-------------|
| **Standard** | Default rate, minimum 15% (DE: 19%, FR: 20%, ES: 21%) |
| **Reduced / Reduced Alt** | Lower rates for qualifying goods (food, books, etc.) |
| **Super Reduced** | Below 5%, grandfathered countries only (ES: 4%, FR: 2.1%) |
| **Parking** | Transitional rate 12%+, limited countries |
| **Zero / Exempt** | 0% or no VAT (medical, financial services) |

Not all countries have all types. Denmark has only standard (25%).

### Data Sources

- **Primary**: EC TEDB SOAP service (`internal/vat/sync.go`) — official EU rates
- **Fallback**: euvatrates.com JSON — community-maintained, used when TEDB fails
- **VIES**: EU VAT number validation (`internal/vat/vies.go`) — for B2B reverse charge

Rates sync automatically at startup + midnight UTC daily. Manual sync available in admin.

### Key Design Decisions

- **VAT resolution priority**: ProductVATOverride (per-country) > Product.vat_category_id > Store default
- **Prices include/exclude VAT**: configurable per store. Extraction vs. addition math in `vat/engine.go`
- **B2B reverse charge**: validated via VIES, results cached 24h in `vies_validation_cache` table
- **Order snapshots**: VAT rate/amount snapshotted on each OrderItem at checkout time
- **Price history**: `product_price_log` table tracks every price change for EU Omnibus Directive (30-day lowest price rule)

---

## Domain Model — Key Concepts

### Products, Attributes, Variants

Products have arbitrary attribute axes (Color, Size, Material) that combine into purchasable variants via Cartesian product.

```
PRODUCT: Leather Messenger Bag
  ATTRIBUTES: Color [Black, Tan, Brown], Size [Standard, Large]
  VARIANTS: Black/Standard, Black/Large, Tan/Standard, ... (6 total)
```

- **Effective price**: `variant.price ?? (product.base_price + SUM(option.price_modifier))`
- **Effective weight**: `variant.weight_grams ?? (product.base_weight_grams + SUM(option.weight_modifier_grams))`
- **Variant generation**: Cartesian product of active options. Auto-SKU from prefix + abbreviations. Preserves existing variants on regeneration.

### Layered BOM

Materials tracked through 3 layers, resolved in order:

1. **Product BOM entries** (common to all variants)
2. **Option entries + modifiers** (per attribute option: add materials, multiply/add/set quantities)
3. **Variant overrides** (rare: replace/add/remove/set_quantity for specific variants)

Applied in attribute position order for deterministic results.
**Producibility**: `min(floor(stock / required))` across all resolved materials.

### Product Revisions

JSONB snapshots of the full product graph (product + variants + attributes + options + BOM + images + categories + VAT overrides) saved on every create/update. Lightweight `product_price_log` table for Omnibus Directive compliance.

### Shipping

Country-aware: admin selects enabled EU countries, only those appear at checkout. Optional shipping zones group countries with similar rates. Calculation: base fee (fixed/weight/size) + per-product extras - free shipping threshold.

### Discounts

Priority-ordered, stackable. Scopes: subtotal, shipping, total. Coupons with usage limits. Applied to net or gross based on store setting.

---

## API Routes

All public routes: `/api/v1/...`. Admin routes: `/admin/...`.

**Public**: products, categories, countries, cart CRUD, coupon, VAT number validation, checkout (Stripe), customer auth, webhooks.

**Admin**: dashboard, products (tabbed CRUD: Details, Attributes, Variants, BOM, Images, VAT), categories, raw materials, orders, discounts, shipping, reports (sales + VAT), settings (VAT config, countries), users, production batches, CSV import/export, global attributes, AI copilot, webhooks.

See `RegisterRoutes()` methods in each handler file for exact paths.

---

## Authentication & Sessions

- **Customer**: JWT (15min access + 7day refresh httpOnly cookie). Guest checkout planned.
- **Admin**: Session-based (httpOnly, secure, SameSite=Strict). PostgreSQL storage. 8hr sliding. 2FA/TOTP mandatory. CSRF on mutations.

---

## Testing

- **Unit/Integration**: Go `testing` + testcontainers-go (PostgreSQL 16). ~955 tests across 17+ packages.
- **E2E**: Playwright — 23 specs covering storefront flows, admin CRUD, checkout, VAT, BOM.
- **Test helpers**: `testutil.SetupTestDB()`, `Truncate(t)`, `SeedEssentials(t)`, fixture functions for products/variants/customers/materials.
- **Patterns**: table-driven tests, no mocking libraries, httptest for HTTP, minimal inline mocks.

---

## Coding Conventions

### Go
- Wrap errors: `fmt.Errorf("...: %w", err)`. Validate at handler. Structured errors.
- sqlc for queries, templ for templates. No globals, constructor injection, Context everywhere.
- Money: `pgtype.Numeric` or `shopspring/decimal`. **NEVER float64** for money.
- VAT calculations: always `decimal` type, round to 2 decimal places at the end.
- Logging: `slog`. Linting: `golangci-lint`.

### SQL / Migrations
- Numbered: `001_name.up.sql` + `.down.sql`. Never modify applied migrations.
- Money: `NUMERIC(12,2)`. VAT rates: `NUMERIC(5,2)`. IDs: UUID. Timestamps: TIMESTAMPTZ.
- Index FKs and filter/sort columns.

### Frontend
- **Admin**: templ + HTMX + Alpine.js + custom `admin.css` (no CSS framework).
- **Storefront**: Nuxt 3, Strict TypeScript, SSR, Tailwind CSS, Pinia.
- **Playwright**: Page Object Model. API-based data setup. Clean state per test. `@critical` tags.

---

## Configuration

```env
PORT=8080, ADMIN_PORT=8081
BASE_URL=https://store.example.com
ADMIN_URL=https://admin.store.example.com
DATABASE_URL=postgres://...
JWT_SECRET=..., SESSION_SECRET=..., TOTP_ISSUER=ForgeCommerce
STRIPE_SECRET_KEY=..., STRIPE_WEBHOOK_SECRET=..., STRIPE_PUBLIC_KEY=...
MEDIA_STORAGE=s3|local, MEDIA_PATH=./media
S3_ENDPOINT=..., S3_ACCESS_KEY_ID=..., S3_SECRET_ACCESS_KEY=...
S3_PUBLIC_BUCKET=..., S3_PUBLIC_BUCKET_URL=..., S3_PRIVATE_BUCKET=...
S3_FORCE_PATH_STYLE=true                  # Required for CEPH/MinIO
SMTP_HOST=..., SMTP_PORT=..., SMTP_FROM=...
VAT_SYNC_ENABLED=true, VAT_SYNC_CRON=0 0 * * *
OPENAI_API_KEY=..., ANTHROPIC_API_KEY=..., GEMINI_API_KEY=..., MISTRAL_API_KEY=...
```

---

## Security Checklist

- [ ] Admin routes behind auth + 2FA middleware
- [ ] CSRF on all admin mutations
- [ ] Rate limiting (login, API, checkout, VIES validation)
- [ ] SQL injection prevention (sqlc/pgx parameterized)
- [ ] XSS prevention (templ auto-escapes, CSP)
- [ ] CORS for storefront origin only
- [ ] Stripe webhook signature verification
- [ ] bcrypt (cost 12+), TOTP secrets encrypted at rest
- [ ] Admin audit log for all writes
- [ ] Session fixation prevention, secure cookies
- [ ] File upload validation (type, size, magic bytes)
- [ ] Variant stock validation at checkout (race condition prevention)
- [ ] VAT number input sanitization (strip spaces, uppercase)
- [ ] Country restriction enforcement at API level (not just UI)

---

## Implementation Status

### Done

| Component | Details |
|-----------|---------|
| **Database** | 25 migrations, 30+ tables (VAT, BOM, orders, shipping, discounts, revisions, price log) |
| **Go API** | ~30k LoC, dual-port, all middleware, 17 services |
| **VAT engine** | Calculation, EC TEDB sync, euvatrates fallback, VIES, scheduler, cache |
| **Admin panel** | 21+ templ templates, 19 handler files, HTMX+Alpine.js, all CRUD |
| **Auth** | Session-based admin (2FA/TOTP), JWT customer, bcrypt, recovery codes |
| **Stripe** | Checkout sessions, webhooks, refunds |
| **Storefront** | ~85% — 7 pages, 6 components, variant picker, VAT display, cart, checkout |
| **AI copilot** | 4 providers (OpenAI, Anthropic, Gemini, Mistral), SEO/description generation |
| **Product revisions** | JSONB snapshots on save, price log for Omnibus Directive |
| **Testing** | ~955 Go tests, 23 Playwright E2E specs |
| **Other** | Global attributes, CSV import/export, production batches, reports (sales + VAT + predictions), S3 media storage |

### Not Yet Started

| Feature | Priority |
|---------|----------|
| **Kubernetes manifests** | HIGH — k8s/ directory needed |
| **Guest checkout** | MEDIUM |
| **Product search** | MEDIUM (Meilisearch planned) |
| **Email templates** | MEDIUM |
| **Wishlist / Reviews** | LOW |
| **Multi-currency / i18n** | LOW |
| **OSS (One-Stop Shop)** | LOW |

---

## Deployment

### Target: K3S Kubernetes

| Component | Details |
|-----------|---------|
| **K8s** | K3S cluster |
| **Ingress** | Traefik CRDs (`IngressRoute`, `Middleware`) — NOT legacy `Ingress` resources |
| **TLS** | Cert-Manager with Let's Encrypt |
| **DB** | PostgreSQL on cluster (host + root password in `.secrets`) |

### Secrets

Two files, both gitignored:
- **`.env`** — local development (Docker Compose, `go run`)
- **`.secrets`** — K8s deployment (all production env vars)

The operator manages `.secrets` manually. `.env.example` serves as template for both.
To update K8s secret: `kubectl create secret generic forgecommerce-env --from-env-file=.secrets -n yaaiecomm --dry-run=client -o yaml | kubectl apply -f -`

### Deployment Procedure

1. Build container images (API + Storefront)
2. Push to registry (`localhost:5000` for dev)
3. Deploy to K3S (`yaaiecomm` namespace) — migrations run automatically on startup
4. Run Playwright E2E against deployed staging URL
5. Promote to production

Health check endpoint: `GET /api/v1/health` on port 8080.

### Reports & Predictions

- Sales: daily bar chart, cumulative line, comparison overlays. Metrics: revenue, VAT collected, order count, AOV.
- VAT report: per-country per-rate-type breakdown for tax filing.
- Prediction: `0.6 * YoY_adjusted + 0.4 * WMA_28d` (or WMA-only if no prior year data).
