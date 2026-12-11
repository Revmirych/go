// Package rediscache implements domain.ReportCache on top of Redis.
package rediscache

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

// keyPrefix namespaces every key written by the ledger.
const keyPrefix = "spendwise:report:v1"

// ReportCache stores generated summaries with a TTL.
type ReportCache struct {
	client *redis.Client
	ttl    time.Duration
	log    *slog.Logger
}

var _ domain.ReportCache = (*ReportCache)(nil)

// New builds the cache. A nil client disables caching (useful in tests).
func New(client *redis.Client, ttl time.Duration, log *slog.Logger) *ReportCache {
	if log == nil {
		log = slog.Default()
	}
	return &ReportCache{client: client, ttl: ttl, log: log}
}

// TTL returns the configured expiration.
func (c *ReportCache) TTL() time.Duration { return c.ttl }

// Key renders the cache key of a user/period pair.
func Key(userID string, from, to time.Time) string {
	return fmt.Sprintf("%s:%s:%s:%s", keyPrefix, userID, domain.FormatDate(from), domain.FormatDate(to))
}

// Get returns a cached summary. The boolean is false on a cache miss.
func (c *ReportCache) Get(ctx context.Context, userID string, from, to time.Time) (domain.Summary, bool, error) {
	if c.client == nil {
		return domain.Summary{}, false, nil
	}

	raw, err := c.client.Get(ctx, Key(userID, from, to)).Bytes()
	if err != nil {
		if err == redis.Nil {
			return domain.Summary{}, false, nil
		}
		return domain.Summary{}, false, fmt.Errorf("redis get: %w", err)
	}

	var summary domain.Summary
	if err := json.Unmarshal(raw, &summary); err != nil {
		// A corrupted entry must never break the request: drop it and
		// report a miss so that the caller recomputes the report.
		c.log.Warn("dropping corrupted cached report",
			slog.String("user_id", userID),
			slog.String("error", err.Error()),
		)
		_ = c.client.Del(ctx, Key(userID, from, to)).Err()
		return domain.Summary{}, false, nil
	}
	if summary.Categories == nil {
		summary.Categories = []domain.CategoryReport{}
	}
	return summary, true, nil
}

// Set stores a summary for the configured TTL.
func (c *ReportCache) Set(ctx context.Context, userID string, from, to time.Time, s domain.Summary) error {
	if c.client == nil {
		return nil
	}
	if s.Categories == nil {
		s.Categories = []domain.CategoryReport{}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("redis set: marshal: %w", err)
	}
	if err := c.client.Set(ctx, Key(userID, from, to), raw, c.ttl).Err(); err != nil {
		return fmt.Errorf("redis set: %w", err)
	}
	return nil
}

// Invalidate drops every cached report of a user. It is called after a
// transaction or budget write, so a stale report can never be served after a
// change (the TTL is only the second line of defence).
func (c *ReportCache) Invalidate(ctx context.Context, userID string) error {
	if c.client == nil {
		return nil
	}
	pattern := fmt.Sprintf("%s:%s:*", keyPrefix, userID)

	var cursor uint64
	for {
		keys, next, err := c.client.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return fmt.Errorf("redis scan: %w", err)
		}
		for _, key := range keys {
			if err := c.client.Del(ctx, key).Err(); err != nil {
				return fmt.Errorf("redis del: %w", err)
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}
	return nil
}
