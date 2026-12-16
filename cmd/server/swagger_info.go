// Package main global Swagger annotations. `swag init` reads this file
// (via `-g swagger_info.go`) to build the top-level OpenAPI/Swagger
// specification — title, version, host, base path, security schemes,
// and tag descriptions with display order. Per-handler `// @…` annotations
// live next to each handler under internal/adapter/inbound/http/.
//
// Regenerate the spec with:
//
//	make swag
//
// The generated files under docs/swagger/ are checked in; CI's make
// swag-check fails a PR whose annotations diverge from them.
//
// @title          Commercial Entitlements Service
// @version        1.0
// @description    Manages per-tenant entitlement sets for the XpertPMS commercial domain.
// @description
// @description    **Capabilities.** Plan-based limits · manual operator overrides · quota addon packs · trial profile assignment · drawdown recording · shortfall raise/resolve · plan catalog read-through.
// @description
// @description    **Route prefixes.** `/api/v1/internal/*` — in-mesh services (mTLS, no JWT). `/api/v1/tenants/*` — tenant-scoped JWT callers. `/api/v1/operator/*` — platform operators.
// @description
// @description    **Tenant isolation.** Every resource is scoped by `x-tenant-id`; cross-tenant reads are blocked by row-level security (RLS-1..RLS-6).
// @description
// @description    Every mutation echoes `record_version` for optimistic-locking (CONC-1).
//
// @contact.name   BCBP Solutions
// @contact.email  sharmila.dayalan@bcbpsolutions.com
//
// @license.name   Proprietary
//
// @host      localhost:8080
// @BasePath  /
//
// @securityDefinitions.apikey XFCC
// @in                         header
// @name                       X-Forwarded-Client-Cert
// @description                mTLS client certificate forwarded by the Istio sidecar. Required on internal routes (/api/v1/internal/*). Format: "By=spiffe://...;URI=spiffe://<your-principal>". In local dev set BILLING_CALLER_PRINCIPAL or USAGE_METERING_CALLER_PRINCIPAL in .env and pass the matching URI value here.
//
// @securityDefinitions.apikey UserID
// @in                         header
// @name                       x-user-id
// @description                Authenticated user UUID injected by the API gateway. Required on tenant and operator routes.
//
// @securityDefinitions.apikey TenantID
// @in                         header
// @name                       x-tenant-id
// @description                Tenant UUID injected by the API gateway. Establishes the RLS scope (RLS-6). Required on tenant and operator routes.
//
// @securityDefinitions.apikey TenantRoles
// @in                         header
// @name                       x-tenant-roles
// @description                Comma-separated role list injected by the API gateway. Operator routes require `platform_operator`; tenant routes require `tenant_owner` or `tenant_admin`.
//
// Tag order defines the display order in Swagger UI (tagsSorter: identity function in swagger_initializer.js).
// Four groups mirror the three route prefixes plus health probes.
//
// @tag.name         internal
// @tag.description  In-mesh service-to-service routes — no JWT, admitted by mTLS principal (X-Forwarded-Client-Cert). ENT-I1 (GET effective set), ENT-I1b (POST recompute), ENT-I2 (GET plan), ENT-I3 (POST drawdown).
//
// @tag.name         tenant
// @tag.description  Tenant-scoped routes — JWT required, x-tenant-roles: tenant_owner or tenant_admin, x-tenant-id must equal :id. ENT-T1 (GET effective set).
//
// @tag.name         operator
// @tag.description  Platform operator routes — JWT required, x-tenant-roles: platform_operator. Effective set read · overrides (ENT-O1/O2) · trial profile (ENT-O3/O4) · addon packs (ENT-O5) · shortfalls (ENT-O6/O7) · plan catalog.
//
// @tag.name         infra
// @tag.description  Health probes and observability — unauthenticated. GET /healthz · /readyz · /livez · /asyncapi.yaml.
package main
