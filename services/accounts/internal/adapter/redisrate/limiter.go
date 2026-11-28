package redisrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/usecase"
	"github.com/redis/go-redis/v9"
)

const operationTimeout = 750 * time.Millisecond

var checkScript = redis.NewScript(`
local retry = 0
for i, key in ipairs(KEYS) do
  local count = redis.call('INCR', key)
  local window = tonumber(ARGV[(i - 1) * 2 + 2])
  if count == 1 or redis.call('PTTL', key) < 0 then
    redis.call('PEXPIRE', key, window)
  end
  if count > tonumber(ARGV[(i - 1) * 2 + 1]) then
    local ttl = redis.call('PTTL', key)
    retry = math.max(retry, ttl, 1)
  end
end
return retry
`)

type Limiter struct {
	client *redis.Client
}

func New(redisURL string) (*Limiter, error) {
	options, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, errors.New("invalid Redis configuration")
	}
	options.DialTimeout = operationTimeout
	options.ReadTimeout = operationTimeout
	options.WriteTimeout = operationTimeout
	options.PoolTimeout = operationTimeout
	options.MaxRetries = -1
	options.ContextTimeoutEnabled = true
	return &Limiter{client: redis.NewClient(options)}, nil
}

func (l *Limiter) Close() error { return l.client.Close() }

func (l *Limiter) Check(ctx context.Context, windows ...usecase.RateLimitWindow) (time.Duration, bool, error) {
	if len(windows) == 0 {
		return 0, false, nil
	}
	keys := make([]string, len(windows))
	args := make([]any, 0, len(windows)*2)
	for i, window := range windows {
		if window.Name == "" || window.Key == "" || window.Limit < 1 || window.Window <= 0 {
			return 0, false, errors.New("invalid rate limit configuration")
		}
		duration := window.Window.Milliseconds()
		if duration < 1 {
			return 0, false, errors.New("invalid rate limit window")
		}
		identity := sha256.Sum256([]byte(window.Key))
		keys[i] = "guidehub:accounts:rate:" + window.Name + ":" + hex.EncodeToString(identity[:])
		args = append(args, window.Limit, duration)
	}
	checkCtx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	result, err := checkScript.Run(checkCtx, l.client, keys, args...).Int64()
	if err != nil {
		return 0, false, fmt.Errorf("check account rate limit: %w", err)
	}
	return time.Duration(result) * time.Millisecond, result > 0, nil
}

type Unavailable struct{}

func (Unavailable) Check(context.Context, ...usecase.RateLimitWindow) (time.Duration, bool, error) {
	return 0, false, errors.New("rate limit dependency unavailable")
}
