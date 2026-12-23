package store

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	storemigrate "houfeng/internal/center/store/migrate"
	"houfeng/internal/center/subscriptions"
	"houfeng/internal/center/vpsassets"
)

func TestCreateSubscriptionIdempotentReplayAfterLostResponseKeepsOneRow(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool := openTemporarySubscriptionIdempotencyPostgresSchema(t, ctx)
	vpsRepo := NewPostgresVPSAssetRepository(pool)
	subRepo := NewPostgresSubscriptionRepository(pool)

	vps, err := vpsRepo.CreateVPSAsset(ctx, vpsassets.CreateInput{
		DisplayName:     "Idempotent Create",
		LifecycleStatus: vpsassets.LifecycleActive,
		UsageStatus:     vpsassets.UsageInUse,
	})
	if err != nil {
		t.Fatalf("CreateVPSAsset error type = %T", err)
	}

	input := subscriptions.CreateInput{
		VPSID:         vps.VPSID,
		Price:         12,
		Currency:      "USD",
		BillingMonths: 1,
		Note:          "lost-response retry",
	}
	const key = "lost-response-sub-001"

	first, replayed, err := subRepo.CreateSubscriptionIdempotent(ctx, input, key)
	if err != nil {
		t.Fatalf("first CreateSubscriptionIdempotent error type = %T", err)
	}
	if replayed {
		t.Fatal("first CreateSubscriptionIdempotent reported replay")
	}

	second, replayed, err := subRepo.CreateSubscriptionIdempotent(ctx, input, key)
	if err != nil {
		t.Fatalf("replay CreateSubscriptionIdempotent error type = %T", err)
	}
	if !replayed {
		t.Fatal("replay CreateSubscriptionIdempotent did not report replay")
	}
	if second.SubscriptionID != first.SubscriptionID {
		t.Fatalf("replayed id = %q, want %q", second.SubscriptionID, first.SubscriptionID)
	}

	conflict, replayed, err := subRepo.CreateSubscriptionIdempotent(ctx, subscriptions.CreateInput{
		VPSID:         vps.VPSID,
		Price:         24,
		Currency:      "USD",
		BillingMonths: 1,
	}, key)
	if !errors.Is(err, subscriptions.ErrIdempotencyKeyReused) {
		t.Fatalf("reused-key sentinel/replayed/result ID empty = %t/%t/%t", errors.Is(err, subscriptions.ErrIdempotencyKeyReused), replayed, conflict.SubscriptionID == "")
	}

	var subscriptionCount int
	if err := pool.QueryRow(ctx, `select count(*) from subscriptions where vps_id = $1`, vps.VPSID).Scan(&subscriptionCount); err != nil {
		t.Fatalf("count subscriptions error type = %T", err)
	}
	if subscriptionCount != 1 {
		t.Fatalf("subscription rows = %d, want 1 after lost-response replay", subscriptionCount)
	}
	var idempotencyCount int
	if err := pool.QueryRow(ctx, `select count(*) from subscription_create_idempotency where idempotency_key = $1`, key).Scan(&idempotencyCount); err != nil {
		t.Fatalf("count idempotency rows error type = %T", err)
	}
	if idempotencyCount != 1 {
		t.Fatalf("idempotency rows = %d, want 1", idempotencyCount)
	}
}

func TestCreateSubscriptionIdempotentDisplayNameIsPartOfTheRequest(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool := openTemporarySubscriptionIdempotencyPostgresSchema(t, ctx)
	vpsRepo := NewPostgresVPSAssetRepository(pool)
	subRepo := NewPostgresSubscriptionRepository(pool)

	vps, err := vpsRepo.CreateVPSAsset(ctx, vpsassets.CreateInput{
		DisplayName:     "Named Create",
		LifecycleStatus: vpsassets.LifecycleActive,
		UsageStatus:     vpsassets.UsageInUse,
	})
	if err != nil {
		t.Fatalf("CreateVPSAsset error type = %T", err)
	}
	named := func(name string) subscriptions.CreateInput {
		return subscriptions.CreateInput{VPSID: vps.VPSID, Price: 12, Currency: "USD", BillingMonths: 1, DisplayName: name}
	}
	const key = "named-sub-001"

	first, _, err := subRepo.CreateSubscriptionIdempotent(ctx, named("东京主机"), key)
	if err != nil {
		t.Fatalf("first CreateSubscriptionIdempotent error type = %T", err)
	}
	if first.DisplayName != "东京主机" {
		t.Fatalf("stored display name matches = %t", first.DisplayName == "东京主机")
	}
	// 只差首尾空白时 normalize 后是同一份请求，按重放返回原记录。
	replay, replayed, err := subRepo.CreateSubscriptionIdempotent(ctx, named("  东京主机 "), key)
	if err != nil || !replayed || replay.SubscriptionID != first.SubscriptionID {
		t.Fatalf("whitespace replay err/replayed/same id = %T/%t/%t", err, replayed, replay.SubscriptionID == first.SubscriptionID)
	}
	if _, _, err := subRepo.CreateSubscriptionIdempotent(ctx, named("大阪主机"), key); !errors.Is(err, subscriptions.ErrIdempotencyKeyReused) {
		t.Fatalf("renamed replay sentinel/error type = %t/%T", errors.Is(err, subscriptions.ErrIdempotencyKeyReused), err)
	}

	var count int
	var storedName string
	if err := pool.QueryRow(ctx, `select count(*), max(display_name) from subscriptions where vps_id = $1`, vps.VPSID).Scan(&count, &storedName); err != nil {
		t.Fatalf("count subscriptions error type = %T", err)
	}
	if count != 1 || storedName != "东京主机" {
		t.Fatalf("one row/name matches = %t/%t", count == 1, storedName == "东京主机")
	}
}

func openTemporarySubscriptionIdempotencyPostgresSchema(t *testing.T, ctx context.Context) *pgxpool.Pool {
	t.Helper()

	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" {
		t.Skip("HOUFENG_POSTGRES_INTEGRATION=1 is required for subscription create idempotency PostgreSQL integration tests")
	}
	databaseURL := strings.TrimSpace(os.Getenv("HOUFENG_DATABASE_URL"))
	if databaseURL == "" {
		t.Skip("HOUFENG_DATABASE_URL is required for subscription create idempotency PostgreSQL integration tests")
	}

	adminConfig, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse HOUFENG_DATABASE_URL error type = %T", err)
	}
	// Parallel tests in this process can observe the same clock tick.
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatalf("generate temporary database name error type = %T", err)
	}
	databaseName := fmt.Sprintf("houfeng_sub_idemp_%x", nonce)
	if !regexp.MustCompile(`^[a-z_][a-z0-9_]*$`).MatchString(databaseName) {
		t.Fatal("generated database name failed the identifier allowlist")
	}

	adminPool, err := pgxpool.NewWithConfig(ctx, adminConfig)
	if err != nil {
		t.Fatalf("open postgres pool for schema setup error type = %T", err)
	}
	t.Cleanup(adminPool.Close)
	quotedDatabase := `"` + strings.ReplaceAll(databaseName, `"`, `""`) + `"`
	if _, err := adminPool.Exec(ctx, `create database `+quotedDatabase); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && regexp.MustCompile(`^[0-9A-Z]{5}$`).MatchString(pgErr.Code) {
			t.Fatalf("create temporary postgres database: SQLSTATE %q", pgErr.Code)
		}
		t.Fatalf("create temporary postgres database error type = %T", err)
	}
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := adminPool.Exec(dropCtx, `drop database if exists `+quotedDatabase+` with (force)`); err != nil {
			t.Errorf("drop temporary postgres database error type = %T", err)
		}
	})

	testConfig := adminConfig.Copy()
	testConfig.ConnConfig.Database = databaseName
	testPool, err := pgxpool.NewWithConfig(ctx, testConfig)
	if err != nil {
		t.Fatalf("open temporary postgres database error type = %T", err)
	}
	t.Cleanup(testPool.Close)
	if err := storemigrate.Apply(ctx, testPool); err != nil {
		t.Fatalf("apply migrations error type = %T", err)
	}
	return testPool
}
