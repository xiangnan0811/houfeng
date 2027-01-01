package deploy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/recordauthority"
)

func applyVerifiedTestState(_ context.Context, _ *pgxpool.Pool, state recordauthority.VerifiedComposeState, apply func(recordauthority.VerifiedComposeState) error) error {
	return apply(state)
}

func TestComposeAuthorityRuntimeHealthTracksOnlyVerifiedFreshMembership(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "records-authority")
	state, err := recordauthority.CreateComposeState(root)
	if err != nil {
		t.Fatalf("CreateComposeState() error = %v", err)
	}
	runtime, err := newComposeAuthorityRuntime(root, state)
	if err != nil {
		t.Fatalf("newComposeAuthorityRuntime() error = %v", err)
	}
	now := time.Unix(1_800_000_000, 0).UTC()
	if runtime.healthyAt(now) {
		t.Fatal("authority is healthy before a verified database heartbeat")
	}

	wantExpiry := now.Add(90 * time.Second)
	heartbeats := 0
	err = runtime.renew(t.Context(), &pgxpool.Pool{}, composeAuthorityServiceDependencies{
		now:               func() time.Time { return now },
		withVerifiedState: applyVerifiedTestState,
		loadState:         recordauthority.LoadComposeState,
		heartbeat: func(_ context.Context, _ *pgxpool.Pool, got recordauthority.VerifiedComposeState, issuedAt time.Time) (time.Time, error) {
			heartbeats++
			if got.DeploymentID != state.DeploymentID || issuedAt != now {
				t.Fatal("authority heartbeat did not use reverified state and supplied issue time")
			}
			return wantExpiry, nil
		},
	})
	if err != nil {
		t.Fatalf("Compose authority renewal error = %v", err)
	}
	if heartbeats != 1 || !runtime.healthyAt(now) || !runtime.healthyAt(wantExpiry.Add(-time.Nanosecond)) || runtime.healthyAt(wantExpiry) {
		t.Fatalf("authority health/heartbeat = %t/%d at bounded lease", runtime.healthyAt(now), heartbeats)
	}

	wantFailure := errors.New("database failure containing authority-secret")
	if err := runtime.renew(t.Context(), &pgxpool.Pool{}, composeAuthorityServiceDependencies{
		now:               func() time.Time { return now.Add(30 * time.Second) },
		withVerifiedState: applyVerifiedTestState,
		loadState:         recordauthority.LoadComposeState,
		heartbeat: func(context.Context, *pgxpool.Pool, recordauthority.VerifiedComposeState, time.Time) (time.Time, error) {
			return time.Time{}, wantFailure
		},
	}); err == nil || errors.Is(err, wantFailure) {
		t.Fatalf("failed renewal error = %v, want redacted failure", err)
	}
	if !runtime.healthyAt(now.Add(89*time.Second)) || runtime.healthyAt(wantExpiry) {
		t.Fatal("failed renewal changed prior lease instead of expiring fail-closed")
	}
}

func TestComposeAuthorityHealthHandlerReflectsOnlyRuntimeLease(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "records-authority")
	state, err := recordauthority.CreateComposeState(root)
	if err != nil {
		t.Fatalf("CreateComposeState() error = %v", err)
	}
	runtime, err := newComposeAuthorityRuntime(root, state)
	if err != nil {
		t.Fatalf("newComposeAuthorityRuntime() error = %v", err)
	}
	now := time.Unix(1_800_000_000, 0).UTC()
	handler := composeAuthorityHealthHandler(runtime, func() time.Time { return now })

	request := httptest.NewRequest(http.MethodGet, composeAuthorityHealthPath, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("pre-heartbeat health status = %d, want 503", response.Code)
	}

	err = runtime.renew(t.Context(), &pgxpool.Pool{}, composeAuthorityServiceDependencies{
		now:               func() time.Time { return now },
		withVerifiedState: applyVerifiedTestState,
		loadState:         recordauthority.LoadComposeState,
		heartbeat: func(context.Context, *pgxpool.Pool, recordauthority.VerifiedComposeState, time.Time) (time.Time, error) {
			return now.Add(90 * time.Second), nil
		},
	})
	if err != nil {
		t.Fatalf("renew authority runtime: %v", err)
	}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("fresh health status = %d, want 204", response.Code)
	}

	for _, badRequest := range []*http.Request{
		httptest.NewRequest(http.MethodPost, composeAuthorityHealthPath, nil),
		httptest.NewRequest(http.MethodGet, "/", nil),
	} {
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, badRequest)
		if response.Code == http.StatusNoContent {
			t.Fatalf("health handler accepted %s %s", badRequest.Method, badRequest.URL.Path)
		}
	}
}

func TestRunComposeAuthorityUsesOnlyVerifiedStateCredentialAndStopsCleanly(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "records-authority")
	state, err := recordauthority.CreateComposeState(root)
	if err != nil {
		t.Fatalf("CreateComposeState() error = %v", err)
	}
	pool := &pgxpool.Pool{}
	ctx, cancel := context.WithCancel(t.Context())
	opened := 0
	closed := 0
	heartbeats := 0
	gateOpen := true
	now := time.Unix(1_800_000_000, 987654321).UTC()
	ticks := make(testComposeAuthorityTicker, 1)
	ticks <- now.Add(30 * time.Second)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for authority test: %v", err)
	}
	err = runComposeAuthorityWithDependencies(ctx, root, listener.Addr().String(), composeAuthorityServiceDependencies{
		loadState: recordauthority.LoadComposeState,
		startupGate: func(_ context.Context, deployment string) error {
			if !gateOpen || deployment != string(state.DeploymentID) {
				return ErrComposeAuthorityBootGate
			}
			return nil
		},
		openPostgres: func(_ context.Context, endpoint composePostgresEndpoint) (*pgxpool.Pool, error) {
			// An interrupted handoff revokes new starts while existing renewals
			// remain subject to the ordinary management guard.
			gateOpen = false
			opened++
			if endpoint.Host != composeDatabaseHost || endpoint.Port != composeDatabasePort || endpoint.Database != composeDatabaseName ||
				endpoint.Role != composeAuthorityRole || endpoint.Password != state.DatabasePassword() {
				t.Fatalf("authority PostgreSQL endpoint = %#v, want fixed role with state-only credential", endpoint)
			}
			return pool, nil
		},
		closePostgres: func(got *pgxpool.Pool) {
			if got != pool {
				t.Fatal("authority closed unknown PostgreSQL pool")
			}
			closed++
		},
		listen: func(network, address string) (net.Listener, error) {
			if network != "tcp" || address != listener.Addr().String() {
				t.Fatalf("authority listener = %q/%q, want configured loopback", network, address)
			}
			return listener, nil
		},
		now: func() time.Time { return now },
		withVerifiedState: func(_ context.Context, _ *pgxpool.Pool, current recordauthority.VerifiedComposeState, apply func(recordauthority.VerifiedComposeState) error) error {
			// Both initial acquisition and periodic inspection can outlast the DB time window.
			now = now.Add(35 * time.Second)
			return apply(current)
		},
		heartbeat: func(_ context.Context, _ *pgxpool.Pool, _ recordauthority.VerifiedComposeState, issuedAt time.Time) (time.Time, error) {
			heartbeats++
			if !issuedAt.Equal(now) {
				t.Fatalf("heartbeat %d predates verification: %v, want %v", heartbeats, issuedAt, now)
			}
			if heartbeats == 2 {
				cancel()
			}
			return time.Unix(issuedAt.Unix()+90, 0).UTC(), nil
		},
		newTicker: func(time.Duration) composeAuthorityTicker { return ticks },
	})
	if err != nil {
		t.Fatalf("runComposeAuthorityWithDependencies() error = %v", err)
	}
	if opened != 1 || closed != 1 || heartbeats != 2 {
		t.Fatalf("authority lifecycle opened=%d closed=%d heartbeats=%d, want 1/1/2", opened, closed, heartbeats)
	}
}

type testComposeAuthorityTicker chan time.Time

func (ticker testComposeAuthorityTicker) C() <-chan time.Time { return ticker }
func (testComposeAuthorityTicker) Stop()                      {}

func TestComposeAuthorityPublishesOnlyVerifiedLeaseAfterGuard(t *testing.T) {
	for _, version := range []string{"V1", "V2"} {
		t.Run(version, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "authority")
			state, err := recordauthority.CreateComposeState(root)
			if err != nil {
				t.Fatal(err)
			}
			if version == "V2" {
				state, err = recordauthority.PrepareComposeMembershipV2(root)
				if err != nil {
					t.Fatal(err)
				}
			}
			runtime, err := newComposeAuthorityRuntime(root, state)
			if err != nil {
				t.Fatal(err)
			}
			pool := &pgxpool.Pool{}
			now := time.Unix(1_800_000_000, 987654321).UTC()
			calls := 0
			deps := composeAuthorityServiceDependencies{
				loadState:         recordauthority.LoadComposeState,
				now:               func() time.Time { return now },
				withVerifiedState: applyVerifiedTestState,
				heartbeat: func(_ context.Context, _ *pgxpool.Pool, current recordauthority.VerifiedComposeState, issuedAt time.Time) (time.Time, error) {
					calls++
					if !issuedAt.Equal(now) || !sameVerifiedComposeAuthorityState(current, state) {
						t.Fatal("stale issue time or changed authority")
					}
					return time.Unix(issuedAt.Unix()+90, 0).UTC(), nil
				},
			}
			if err := runtime.renew(t.Context(), pool, deps); err != nil {
				t.Fatal(err)
			}
			previous := time.Unix(now.Unix()+90, 0).UTC()
			now = now.Add(30 * time.Second)
			postFailure := true
			deps.withVerifiedState = func(_ context.Context, _ *pgxpool.Pool, current recordauthority.VerifiedComposeState, apply func(recordauthority.VerifiedComposeState) error) error {
				now = now.Add(65 * time.Second)
				if runtime.healthyAt(now) {
					t.Fatal("old lease survived expiry during guard wait")
				}
				if err := apply(current); err != nil {
					return err
				}
				if runtime.healthyAt(now) {
					t.Fatal("lease published before guard exit")
				}
				if postFailure {
					return errors.New("guard post-check failed")
				}
				return nil
			}
			if err := runtime.renew(t.Context(), pool, deps); err == nil || calls != 2 || !runtime.expiresAt.Equal(previous) {
				t.Fatal("guard failure published or discarded the prior expiry")
			}
			postFailure = false
			if err := runtime.renew(t.Context(), pool, deps); err != nil {
				t.Fatal(err)
			}
			expiry := time.Unix(now.Unix()+90, 0).UTC()
			if !runtime.healthyAt(expiry.Add(-time.Nanosecond)) || runtime.healthyAt(expiry) {
				t.Fatal("expiry must be exactly 90 seconds after the actual whole-second issue time")
			}
			deps.withVerifiedState = applyVerifiedTestState
			deps.heartbeat = func(context.Context, *pgxpool.Pool, recordauthority.VerifiedComposeState, time.Time) (time.Time, error) {
				calls++
				return expiry.Add(time.Second), nil
			}
			if err := runtime.renew(t.Context(), pool, deps); err == nil || calls != 4 || !runtime.expiresAt.Equal(expiry) {
				t.Fatal("invalid receipt accepted or changed expiry")
			}
			ctx, cancel := context.WithCancel(t.Context())
			deps.withVerifiedState = func(_ context.Context, _ *pgxpool.Pool, current recordauthority.VerifiedComposeState, apply func(recordauthority.VerifiedComposeState) error) error {
				cancel()
				return apply(current)
			}
			defer cancel()
			if err := runtime.renew(ctx, pool, deps); err == nil || calls != 4 || !runtime.expiresAt.Equal(expiry) {
				t.Fatal("cancelled renewal submitted a heartbeat or changed expiry")
			}
		})
	}
}

func TestComposeAuthorityRuntimeRejectsStateDriftBeforeHeartbeat(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "records-authority")
	state, err := recordauthority.CreateComposeState(root)
	if err != nil {
		t.Fatalf("CreateComposeState() error = %v", err)
	}
	runtime, err := newComposeAuthorityRuntime(root, state)
	if err != nil {
		t.Fatalf("newComposeAuthorityRuntime() error = %v", err)
	}
	deploymentIDPath := filepath.Join(root, "public", "deployment-id")
	if err := os.WriteFile(deploymentIDPath, []byte("dp-corrupt\n"), 0o644); err != nil {
		t.Fatalf("corrupt deployment identity: %v", err)
	}
	heartbeats := 0
	err = runtime.renew(t.Context(), &pgxpool.Pool{}, composeAuthorityServiceDependencies{
		now:               time.Now,
		withVerifiedState: applyVerifiedTestState,
		loadState:         recordauthority.LoadComposeState,
		heartbeat: func(context.Context, *pgxpool.Pool, recordauthority.VerifiedComposeState, time.Time) (time.Time, error) {
			heartbeats++
			return time.Time{}, nil
		},
	})
	if err == nil || heartbeats != 0 {
		t.Fatalf("state drift result = error %v/heartbeats %d, want fail before database mutation", err, heartbeats)
	}
}

func TestComposeAuthorityStateComparisonIncludesV2Inventory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "authority")
	if _, err := recordauthority.CreateComposeState(root); err != nil {
		t.Fatal(err)
	}
	state, err := recordauthority.PrepareComposeMembershipV2(root)
	if err != nil {
		t.Fatal(err)
	}
	current, err := recordauthority.LoadComposeState(root)
	if err != nil || !sameVerifiedComposeAuthorityState(state, current) {
		t.Fatalf("canonical state mismatch: %v", err)
	}
	changedRotation := *current.MembershipRotation
	changedRotation.NextIdentitySetEpoch++
	current.MembershipRotation = &changedRotation
	if sameVerifiedComposeAuthorityState(state, current) {
		t.Fatal("state comparison accepted a changed rotation")
	}
	current, err = recordauthority.LoadComposeState(root)
	if err != nil {
		t.Fatal(err)
	}
	current.Memberships[1].QueueAdmitted = false
	if sameVerifiedComposeAuthorityState(state, current) {
		t.Fatal("state comparison accepted a changed member")
	}
	current, err = recordauthority.LoadComposeState(root)
	if err != nil {
		t.Fatal(err)
	}
	current.MembershipVersion = 1
	if sameVerifiedComposeAuthorityState(state, current) {
		t.Fatal("state comparison accepted a changed membership version")
	}
}

func TestComposeAuthorityRuntimeUsesFixedInternalTopology(t *testing.T) {
	t.Parallel()

	if composeAuthorityRefreshInterval != 30*time.Second {
		t.Fatalf("authority refresh interval = %s, want 30s", composeAuthorityRefreshInterval)
	}
	if composeAuthorityHealthAddress != "127.0.0.1:16002" || composeAuthorityHealthPath != "/healthz" {
		t.Fatalf("authority health endpoint = %q%q, want loopback-only fixed endpoint", composeAuthorityHealthAddress, composeAuthorityHealthPath)
	}
}
