//go:build integration

package kv_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/groupkv/kvtest"
	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/testvalkey"
)

// diffScript runs on both stores. "~<duration>" moves both clocks; every other line is a command.
var diffScript = []string{
	"INCR c", "INCR c", "INCR c",
	"DECR c", "INCRBY c 10", "INCRBY c -4", "DECRBY c 3", "DECR fresh", "INCRBY fresh2 -7",
	"SET s abc", "INCR s", "INCRBY s 1", "SADD set a", "INCR set", "DECRBY set 1", "GET set", "HGET set f",
	"SET lz 007", "INCR lz", "SET neg0 -0", "INCR neg0", "SET plus +5", "INCR plus", "SET sp \" 5\"", "INCR sp",
	"INCRBY c 007", "INCRBY c -0", "INCRBY c +1", "INCRBY c 1.5", "SET fl 1.5", "INCR fl",
	"SET big 9223372036854775806", "INCR big", "INCR big", "GET big",
	"SET small -9223372036854775807", "DECR small", "DECR small",
	"DECRBY z -9223372036854775808", "INCRBY z 9223372036854775807", "INCRBY z 1",
	"SET min -9223372036854775808", "DECRBY min 1", "INCRBY min -1", "GET min",
	"SET once 1 EX 600 NX", "SET once 1 EX 600 NX", "TTL once", "~601s", "SET once 1 EX 600 NX", "GET once",
	"SET xx 1 XX", "SET xx 1", "SET xx 2 XX", "GET xx",
	"SET ttl1 a EX 100", "SET ttl1 b KEEPTTL", "TTL ttl1", "SET ttl1 c", "TTL ttl1",
	"SET ttl2 a PX 5000", "TTL ttl2", "SET ttl2 b KEEPTTL NX", "SET ttl2 b XX KEEPTTL", "TTL ttl2", "GET ttl2",
	"SADD over a", "SADD over b", "SADD over c", "SCARD over", "SET over v", "GET over", "SCARD over", "SISMEMBER over a",
	"HSET hover f v", "SET hover v", "HLEN hover", "GET hover",
	"SET g3 3", "GET g3", "SET g15 1.5", "GET g15", "SET gt true", "GET gt", "SET g0 0", "GET g0", "SET gabc abc", "GET gabc",
	"SET gempty \"\"", "GET gempty", "EXISTS gempty", "GET nope", "EXISTS nope",
	"SADD st m", "SADD st m", "SCARD st", "SISMEMBER st m", "SISMEMBER st x", "SREM st x", "SREM st m", "EXISTS st", "SCARD st",
	"SADD st \"\"", "SISMEMBER st \"\"", "SREM st \"\"", "EXISTS st",
	"SET str v", "SADD str m", "SREM str m", "SISMEMBER str m", "SCARD str", "SREM missing m",
	"HSET h f v1", "HSET h f v2", "HGET h f", "HEXISTS h f", "HLEN h", "HINCRBY h n 5", "HINCRBY h n -2", "HGET h n",
	"HINCRBY h f 1", "HINCRBY h n 9223372036854775807", "HDEL h f", "HDEL h f", "HDEL h n", "EXISTS h", "HLEN h", "HGET h f",
	"HSET str f v", "HGET str f", "HEXISTS str f", "HLEN str", "HDEL str f", "HINCRBY str f 1", "HGET missing f", "HEXISTS missing f",
	"HINCRBY h2 n 007",
	"SET e v", "EXPIRE e 0", "EXISTS e", "SET e v", "EXPIRE e -5", "EXISTS e", "EXPIRE missing 10", "PERSIST missing",
	"SET p v", "PERSIST p", "EXPIRE p 50", "TTL p", "PERSIST p", "TTL p", "PERSIST p",
	"SADD es a", "EXPIRE es 10", "TTL es", "~11s", "EXISTS es", "SCARD es", "SADD es b", "SCARD es", "TTL es",
	"EXPIRE p 1.5", "EXPIRE p abc",
	"TTL missing", "SET t v", "TTL t", "SET t v EX 600", "~400ms", "TTL t", "~599s", "TTL t", "~1s", "TTL t", "EXISTS t",
	"DEL t", "DEL t", "DEL str", "DEL h2", "EXISTS h2",
}

// Deliberate differences, kept out of the script or removed by normalizing: GET/HGET also return
// number and bool, EXISTS/SISMEMBER/HEXISTS return booleans, SET returns ok; every result has full;
// keys over 256 bytes and values over 4096 bytes fail with kv_too_large; keys with whitespace or
// control characters fail with kv_key_invalid.

func normalizeOurs(cmd groupkv.Command, res groupkv.Result, err error) string {
	if err != nil {
		if e, ok := errors.AsType[*groupkv.Error](err); ok {
			return "err:" + e.Reason
		}
		return "err:" + err.Error()
	}
	f := res.Fields
	switch cmd.Name {
	case "GET", "HGET":
		if f["exists"] != true {
			return "nil"
		}
		return "str:" + f["value"].(string)
	case "SET":
		if f["ok"] == true {
			return "ok"
		}
		return "nil"
	case "EXISTS", "SISMEMBER", "HEXISTS":
		if f["value"] == true {
			return "int:1"
		}
		return "int:0"
	}
	return fmt.Sprintf("int:%d", f["value"])
}

func normalizeValkey(v any, err error) string {
	switch {
	case errors.Is(err, redis.Nil):
		return "nil"
	case err != nil:
		msg := err.Error()
		switch {
		case strings.HasPrefix(msg, "WRONGTYPE"):
			return "err:" + groupkv.ReasonWrongType
		case strings.Contains(msg, "overflow"):
			return "err:" + groupkv.ReasonOverflow
		case strings.Contains(msg, "not an integer"), strings.Contains(msg, "not a valid float"):
			return "err:" + groupkv.ReasonNotInteger
		}
		return "err:" + msg
	}
	switch x := v.(type) {
	case string:
		if x == "OK" {
			return "ok"
		}
		return "str:" + x
	case int64:
		return fmt.Sprintf("int:%d", x)
	}
	return fmt.Sprintf("%T:%v", v, v)
}

// advanceValkey moves Valkey's clock for the keys under prefix by shortening their TTLs.
func advanceValkey(ctx context.Context, t *testing.T, rdb *redis.Client, prefix string, d time.Duration) {
	t.Helper()
	keys, err := rdb.Keys(ctx, prefix+"*").Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		left, err := rdb.PTTL(ctx, k).Result()
		if err != nil {
			t.Fatal(err)
		}
		if left < 0 {
			continue
		}
		if left -= d; left <= 0 {
			err = rdb.Del(ctx, k).Err()
		} else {
			err = rdb.PExpire(ctx, k, left).Err()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// group-kvdb: the group KV store answers like Valkey. The same script runs on a served group's store
// and on a real Valkey database of its own (never miniredis, whose behaviour is what is in doubt),
// and every step must agree.
func TestKV12_MatchesValkey(t *testing.T) {
	testvalkey.RequireRealValkey(t)
	t.Parallel()
	ctx := context.Background()
	rdb, err := kv.New(testvalkey.Claim(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rdb.Close() })
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	prefix := "mdm:test:gkvdiff:" + hex.EncodeToString(b) + ":"
	t.Cleanup(func() {
		if keys, _ := rdb.Keys(context.Background(), prefix+"*").Result(); len(keys) > 0 {
			_ = rdb.Del(context.Background(), keys...).Err()
		}
	})

	clk := testutil.NewClock()
	env := testutil.StartApp(t, testutil.AppOptions{TuneGroupKV: func(o *groupkv.Options) { o.Clock = clk.Now }})
	g := env.ServeGroup(t, testutil.GroupOptions{})
	setLimits(t, env, g.ID, new(groupkv.Unlimited), nil, nil, false)

	for i, line := range diffScript {
		if strings.HasPrefix(line, "~") {
			d, err := time.ParseDuration(line[1:])
			if err != nil {
				t.Fatal(err)
			}
			clk.Advance(d)
			advanceValkey(ctx, t, rdb, prefix, d)
			continue
		}
		cmd, args, err := kvtest.Line(line)
		if err != nil {
			t.Fatal(err)
		}
		res, err := env.GroupKV.Exec(ctx, groupkv.Request{GroupID: g.ID, Cmd: cmd, Args: args})
		ours := normalizeOurs(cmd, res, err)

		vargs := []any{cmd.Name, prefix + string(args[0])}
		for _, a := range args[1:] {
			vargs = append(vargs, string(a))
		}
		raw, iss := condexpr.SplitArgs(line)
		if iss != nil {
			t.Fatalf("step %d %q: %v", i, line, iss)
		}
		for _, o := range raw[1+len(args):] {
			vargs = append(vargs, o.Text)
		}
		theirs := normalizeValkey(rdb.Do(ctx, vargs...).Result())
		if ours != theirs {
			t.Errorf("step %d %q: group KV %s, Valkey %s", i, line, ours, theirs)
		}
	}
}
