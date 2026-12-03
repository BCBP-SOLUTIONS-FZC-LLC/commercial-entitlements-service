// Package valkey implements the Valkey/Redis cache for the Commercial
// Entitlements service. The ent:* keys are advisory: cache errors are returned
// to callers, who MUST NOT fail the business operation on them (CACHE-1).
// The ENT-D13 token ceiling is not advisory: it is the value the Rate Limit
// Service enforces (ENT-INV-8, UM-OQ-1), so its writes are retried and counted
// here (ENT-D13d).
package valkey

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

const (
	effectiveSetTTL = 5 * time.Minute
	planTTL         = 10 * time.Minute
	// ENT-D13: quota ceiling TTL slightly longer than a billing month. It is
	// a garbage-collection bound for gone tenants; R-1's monthly refresh and
	// quota-reset's rewrite keep stable tenants well inside it (ENT-D13d).
	quotaCeilingTTL = 32 * 24 * time.Hour

	// ENT-D13d: in-request attempts for a ceiling write, with backoff between
	// them. A write still failing after these is counted outcome=failed and is
	// retried by the next recompute or quota-reset run.
	ceilingWriteAttempts = 3

	// dial/read/write timeouts match reference valkey adapter
	dialTimeout  = 100 * time.Millisecond
	readTimeout  = 50 * time.Millisecond
	writeTimeout = 50 * time.Millisecond
)

// Cache is the Valkey/Redis-backed advisory cache.
type Cache struct {
	rdb *redis.Client
	log port.Logger
}

// New creates a Cache from a Valkey/Redis address or URL.
// address may be "host:port" or a full rediss:// URL.
func New(address string) *Cache {
	rdb := newClient(address)
	return &Cache{rdb: rdb}
}

// WithLogger attaches a logger for cache error diagnostics. It also routes
// go-redis's own internal logs (pool and connection notices, which it writes
// to stderr by default) through the same platform-gincommon logger. go-redis
// has one process-wide logger, so the last call wins; every binary wires the
// same logger.
func (c *Cache) WithLogger(l port.Logger) *Cache {
	c.log = l
	if l != nil {
		redis.SetLogger(redisLogger{l: l})
	}
	return c
}

// redisLogger adapts the platform-gincommon logger to go-redis's internal
// Logging interface. go-redis only logs problems, so entries go out at warn.
type redisLogger struct{ l port.Logger }

func (r redisLogger) Printf(_ context.Context, format string, v ...interface{}) {
	r.l.Warn("valkey client", map[string]any{"component": "go-redis", "detail": fmt.Sprintf(format, v...)})
}

func (c *Cache) logger() port.Logger {
	if c.log != nil {
		return c.log
	}
	return port.NopLogger{}
}

// newClient builds a redis.Client from an address or URL. Only a URL with a
// host ("redis://host:6379", "rediss://…") is parsed as one: "redis:6379" (a
// host named redis) parses with scheme "redis" and no host, and
// redis.ParseURL would then dial localhost.
func newClient(address string) *redis.Client {
	if u, err := url.Parse(address); err == nil && (u.Scheme == "redis" || u.Scheme == "rediss") && u.Host != "" {
		opts, err := redis.ParseURL(address)
		if err == nil {
			opts.DialTimeout = dialTimeout
			opts.ReadTimeout = readTimeout
			opts.WriteTimeout = writeTimeout
			opts.MaxRetries = -1
			opts.MinRetryBackoff = -1
			opts.MaxRetryBackoff = -1
			opts.PoolTimeout = dialTimeout + 10*time.Millisecond
			return redis.NewClient(opts)
		}
	}
	// Plain host:port form.
	return redis.NewClient(&redis.Options{
		Addr:            address,
		DialTimeout:     dialTimeout,
		ReadTimeout:     readTimeout,
		WriteTimeout:    writeTimeout,
		MaxRetries:      -1,
		MinRetryBackoff: -1,
		MaxRetryBackoff: -1,
		Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			d := &net.Dialer{Timeout: dialTimeout}
			return d.DialContext(ctx, network, addr)
		},
	})
}

// Close flushes pending commands and closes the pool.
func (c *Cache) Close() error {
	return c.rdb.Close()
}

// Health pings the Valkey server.
func (c *Cache) Health(ctx context.Context) error {
	return c.rdb.Ping(ctx).Err()
}

// ── Effective-set cache ───────────────────────────────────────────────────

// GetEffectiveSet returns the cached EffectiveSet for a tenant, if any.
// CACHE-1: all error paths return (nil, nil) so the caller falls through to
// Postgres without blocking the business operation.
func (c *Cache) GetEffectiveSet(ctx context.Context, tenantID uuid.UUID) (*domain.EffectiveSet, error) {
	data, err := c.rdb.Get(ctx, effectiveSetKey(tenantID)).Bytes()
	if err == redis.Nil {
		metrics.IncCacheMiss("effective_set")
		return nil, nil
	}
	if err != nil { //nolint:nilerr
		c.logger().Warn("valkey: GetEffectiveSet error — degrading to Postgres",
			map[string]interface{}{"tenant_id": tenantID, "error": err.Error()})
		metrics.IncCacheMiss("effective_set")
		return nil, nil //nolint:nilerr
	}
	var es domain.EffectiveSet
	if err := json.Unmarshal(data, &es); err != nil { //nolint:nilerr
		// Corrupted cache entry — treat as a miss and let it be overwritten.
		c.logger().Warn("valkey: GetEffectiveSet unmarshal failed — treating as miss",
			map[string]interface{}{"tenant_id": tenantID, "error": err.Error()})
		metrics.IncCacheMiss("effective_set")
		return nil, nil //nolint:nilerr
	}
	metrics.IncCacheHit("effective_set")
	return &es, nil
}

// SetEffectiveSet writes an EffectiveSet to cache.
func (c *Cache) SetEffectiveSet(ctx context.Context, tenantID uuid.UUID, es *domain.EffectiveSet) error {
	data, err := json.Marshal(es)
	if err != nil {
		return err
	}
	return c.rdb.Set(ctx, effectiveSetKey(tenantID), data, effectiveSetTTL).Err()
}

// InvalidateEffectiveSet removes the cached EffectiveSet for a tenant.
func (c *Cache) InvalidateEffectiveSet(ctx context.Context, tenantID uuid.UUID) error {
	return c.rdb.Del(ctx, effectiveSetKey(tenantID)).Err()
}

// ── Plan cache ────────────────────────────────────────────────────────────

// GetPlan returns the cached Plan for a plan code, if any.
// CACHE-1: all error paths return (nil, nil) so the caller falls through to
// the catalog service without blocking the business operation.
func (c *Cache) GetPlan(ctx context.Context, planCode string) (*domain.Plan, error) {
	data, err := c.rdb.Get(ctx, planKey(planCode)).Bytes()
	if err == redis.Nil {
		metrics.IncCacheMiss("plan")
		return nil, nil
	}
	if err != nil { //nolint:nilerr
		c.logger().Warn("valkey: GetPlan error — degrading to catalog",
			map[string]interface{}{"plan_code": planCode, "error": err.Error()})
		metrics.IncCacheMiss("plan")
		return nil, nil //nolint:nilerr
	}
	var plan domain.Plan
	if err := json.Unmarshal(data, &plan); err != nil { //nolint:nilerr
		// Corrupted cache entry — treat as a miss and let it be overwritten.
		c.logger().Warn("valkey: GetPlan unmarshal failed — treating as miss",
			map[string]interface{}{"plan_code": planCode, "error": err.Error()})
		metrics.IncCacheMiss("plan")
		return nil, nil //nolint:nilerr
	}
	metrics.IncCacheHit("plan")
	return &plan, nil
}

// SetPlan writes a Plan to cache.
func (c *Cache) SetPlan(ctx context.Context, plan *domain.Plan) error {
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	return c.rdb.Set(ctx, planKey(plan.Code), data, planTTL).Err()
}

// InvalidatePlan removes the cached Plan for a plan code.
func (c *Cache) InvalidatePlan(ctx context.Context, planCode string) error {
	return c.rdb.Del(ctx, planKey(planCode)).Err()
}

// ── ENT-D13: Quota ceiling & usage counter ────────────────────────────────

// ceilingWriteBackoff is the wait before attempt n+1 (n = 1, 2, ...). A var so
// tests can shorten it.
var ceilingWriteBackoff = func(n int) time.Duration {
	return time.Duration(n) * 25 * time.Millisecond
}

// SetQuotaCeiling writes (SET) the ENT-D13 token ceiling the Rate Limit
// Service enforces. nil (unlimited) is written as the sentinel
// domain.QuotaCeilingUnlimited, never by deleting the key (ENT-D13c): a missing
// key is refused fail-closed (ENT-RISK-1).
func (c *Cache) SetQuotaCeiling(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, ceiling *int64) error {
	key := quotaCeilingKey(tenantID, limitKey)
	val := ceilingValue(ceiling)
	return c.writeCeiling(ctx, "set", func() error {
		return c.rdb.Set(ctx, key, val, quotaCeilingTTL).Err()
	})
}

// RefreshQuotaCeiling implements port.Cache (R-1): SET NX restores a missing
// key; otherwise only the TTL is extended, never the value. nil restores the
// unlimited sentinel (ENT-D13c).
func (c *Cache) RefreshQuotaCeiling(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, ceiling *int64) error {
	key := quotaCeilingKey(tenantID, limitKey)
	val := ceilingValue(ceiling)
	return c.writeCeiling(ctx, "refresh", func() error {
		set, err := c.rdb.SetNX(ctx, key, val, quotaCeilingTTL).Result()
		if err != nil || set {
			return err
		}
		return c.rdb.Expire(ctx, key, quotaCeilingTTL).Err()
	})
}

// DeleteQuotaCeiling removes the ceiling key. Only for a tenant Core no longer
// knows (ForgetTenant, F1); the Rate Limit Service then refuses it.
func (c *Cache) DeleteQuotaCeiling(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) error {
	key := quotaCeilingKey(tenantID, limitKey)
	return c.writeCeiling(ctx, "delete", func() error {
		return c.rdb.Del(ctx, key).Err()
	})
}

// writeCeiling runs one ceiling write with ENT-D13d's in-request retries and
// records commercial_entitlements_quota_ceiling_writes_total{kind,outcome}:
// ok (first attempt), retried (a later attempt) or failed (all attempts).
func (c *Cache) writeCeiling(ctx context.Context, op string, write func() error) error {
	var err error
	for attempt := 1; attempt <= ceilingWriteAttempts; attempt++ {
		if err = write(); err == nil {
			if attempt == 1 {
				metrics.IncQuotaCeilingWrite(op, "ok")
			} else {
				metrics.IncQuotaCeilingWrite(op, "retried")
			}
			return nil
		}
		if attempt == ceilingWriteAttempts {
			break
		}
		select {
		case <-ctx.Done():
			metrics.IncQuotaCeilingWrite(op, "failed")
			return fmt.Errorf("quota ceiling %s: %w (after %d attempts)", op, err, attempt)
		case <-time.After(ceilingWriteBackoff(attempt)):
		}
	}
	metrics.IncQuotaCeilingWrite(op, "failed")
	return fmt.Errorf("quota ceiling %s: %w (after %d attempts)", op, err, ceilingWriteAttempts)
}

// ceilingValue encodes a ceiling for Valkey: the integer, or the unlimited
// sentinel for nil.
func ceilingValue(ceiling *int64) interface{} {
	if ceiling == nil {
		return domain.QuotaCeilingUnlimited
	}
	return *ceiling
}

// DeleteUsageCounter deletes one tenant's usage counter for a period
// (conversion counter reset, ENT-D13e). The Rate Limit Service's next INCR
// starts it again from 1.
func (c *Cache) DeleteUsageCounter(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, period string) error {
	return c.rdb.Del(ctx, usageCounterKey(tenantID, limitKey, period)).Err()
}

// DeleteUsageCounters removes all quota:usage:*:{limitKey}:{period} keys via
// SCAN+DEL, allowing the reconciler to flush stale counters without enumerating
// all tenant IDs from Postgres. Returns the total number of keys deleted.
func (c *Cache) DeleteUsageCounters(ctx context.Context, limitKey domain.LimitKey, period string) (int64, error) {
	pattern := fmt.Sprintf("quota:usage:*:%s:%s", limitKey, period)
	var totalDeleted int64
	var cursor uint64
	for {
		keys, nextCursor, err := c.rdb.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return totalDeleted, err
		}
		if len(keys) > 0 {
			deleted, err := c.rdb.Del(ctx, keys...).Result()
			if err != nil {
				return totalDeleted, err
			}
			totalDeleted += deleted
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return totalDeleted, nil
}

// ── Key builders ──────────────────────────────────────────────────────────

func effectiveSetKey(tenantID uuid.UUID) string {
	return fmt.Sprintf("ent:tenant:%s", tenantID)
}

func planKey(planCode string) string {
	return fmt.Sprintf("ent:plans:%s", planCode)
}

// quotaCeilingKey is the ENT-D13 ceiling key read by the downstream quota enforcer.
// Schema: quota:tenant:{tenant_id}:{limit_key}
func quotaCeilingKey(tenantID uuid.UUID, limitKey domain.LimitKey) string {
	return fmt.Sprintf("quota:tenant:%s:%s", tenantID, limitKey)
}

// usageCounterKey is the ENT-D13 per-period usage counter.
// Schema: quota:usage:{tenant_id}:{limit_key}:{period}
// where period is YYYY-MM.
func usageCounterKey(tenantID uuid.UUID, limitKey domain.LimitKey, period string) string {
	return fmt.Sprintf("quota:usage:%s:%s:%s", tenantID, limitKey, period)
}

// Ensure Cache implements port.Cache at compile time.
var _ port.Cache = (*Cache)(nil)
