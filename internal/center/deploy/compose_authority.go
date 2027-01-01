package deploy

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordauthority"
)

const (
	composeAuthorityRefreshInterval = 30 * time.Second
	composeAuthorityHealthAddress   = "127.0.0.1:16002"
	composeAuthorityHealthPath      = "/healthz"
)

var (
	ErrComposeAuthorityLoadState = errors.New("load Compose Records authority state failed")
	ErrComposeAuthorityBootGate  = errors.New("verify Compose Records authority managed boot receipt failed")
	ErrComposeAuthorityOpenDB    = errors.New("open Compose Records authority PostgreSQL connection failed")
	ErrComposeAuthorityListen    = errors.New("start Compose Records authority health listener failed")
	ErrComposeAuthorityHeartbeat = errors.New("renew Compose Records authority membership failed")
	ErrComposeAuthorityServe     = errors.New("serve Compose Records authority health endpoint failed")
)

type composeAuthorityRuntime struct {
	root     string
	baseline recordauthority.VerifiedComposeState

	mu        sync.RWMutex
	expiresAt time.Time
}

type composeAuthorityTicker interface {
	C() <-chan time.Time
	Stop()
}

type systemComposeAuthorityTicker struct {
	ticker *time.Ticker
}

func (ticker systemComposeAuthorityTicker) C() <-chan time.Time { return ticker.ticker.C }
func (ticker systemComposeAuthorityTicker) Stop()               { ticker.ticker.Stop() }

type composeAuthorityServiceDependencies struct {
	loadState         func(string) (recordauthority.VerifiedComposeState, error)
	startupGate       func(context.Context, string) error
	openPostgres      func(context.Context, composePostgresEndpoint) (*pgxpool.Pool, error)
	closePostgres     func(*pgxpool.Pool)
	listen            func(string, string) (net.Listener, error)
	now               func() time.Time
	withVerifiedState func(context.Context, *pgxpool.Pool, recordauthority.VerifiedComposeState, func(recordauthority.VerifiedComposeState) error) error
	heartbeat         func(context.Context, *pgxpool.Pool, recordauthority.VerifiedComposeState, time.Time) (time.Time, error)
	newTicker         func(time.Duration) composeAuthorityTicker
}

// RunComposeAuthority runs the fixed single-host authority. It owns only the
// constrained heartbeat credential recovered from durable signed state.
func RunComposeAuthority(ctx context.Context) error {
	managedBoot := os.Getenv(attachments.ManagedLocalBootEnv) == "true"
	var startupGate func(context.Context, string) error
	if managedBoot {
		startupGate = attachments.WaitManagedLocalBootStartup
	}
	return runComposeAuthorityWithDependencies(ctx, composeAuthorityStateRoot, composeAuthorityHealthAddress, composeAuthorityServiceDependencies{
		loadState:    recordauthority.LoadComposeState,
		startupGate:  startupGate,
		openPostgres: openComposePostgres,
		closePostgres: func(pool *pgxpool.Pool) {
			pool.Close()
		},
		listen:    net.Listen,
		now:       func() time.Time { return time.Now().UTC() },
		heartbeat: heartbeatComposeAuthorityAt,
		withVerifiedState: func(ctx context.Context, pool *pgxpool.Pool, state recordauthority.VerifiedComposeState, apply func(recordauthority.VerifiedComposeState) error) error {
			return withDefaultComposeManagementGuard(ctx, pool, OrdinaryComposeGuardRoot, func(maintenance *SourceMaintenanceConfig) error {
				current, err := recordauthority.LoadComposeState(composeAuthorityStateRoot)
				if err != nil || !sameVerifiedComposeAuthorityState(current, state) ||
					recordauthority.VerifyActivationReceipt(composeAuthorityStateRoot, current) != nil {
					return ErrComposeAuthorityLoadState
				}
				if recovery, recovered := current.RecoveryCredentialBinding(); recovered {
					if managedBoot || maintenance == nil || maintenance.BirthInstalled ||
						recordauthority.VerifyMembershipRotationReceipt(composeAuthorityStateRoot, current) != nil ||
						verifyRecoveredComposeAuthority(ctx, pool, current, maintenance, recovery) != nil {
						return ErrComposeAuthorityLoadState
					}
				} else if maintenance == nil {
					if current.MembershipVersion != 2 || recordauthority.VerifyMembershipRotationReceipt(composeAuthorityStateRoot, current) != nil {
						return ErrComposeAuthorityLoadState
					}
				} else if current.MembershipVersion == 2 {
					if maintenance.BirthInstalled || maintenance.Witness.Epoch != 1 || recordauthority.VerifyMembershipRotationReceipt(composeAuthorityStateRoot, current) != nil {
						return ErrComposeAuthorityLoadState
					}
					admission, err := readSourceAdmission(ctx, pool)
					if err != nil || admission == nil || admission.Generation != 1 || admission.Mode != "active" || admission.RecoveryID != "" || admission.Witness != maintenance.Witness || admission.DeploymentID != string(current.DeploymentID) {
						return ErrComposeAuthorityLoadState
					}
				} else if current.MembershipVersion != 1 {
					return ErrComposeAuthorityLoadState
				}
				if managedBoot && maintenance != nil {
					return ErrComposeAuthorityHeartbeat
				}
				if _, err := inspectPublishedComposeBirthLaunch(ctx, pool, current, maintenance, filepath.Dir(composeCenterDeploymentIDPath), true, normalComposeExecutablePaths()); err != nil {
					return ErrComposeAuthorityHeartbeat
				}
				return apply(current)
			})
		},
		newTicker: func(interval time.Duration) composeAuthorityTicker {
			return systemComposeAuthorityTicker{ticker: time.NewTicker(interval)}
		},
	})
}

func runComposeAuthorityWithDependencies(
	ctx context.Context,
	stateRoot string,
	healthAddress string,
	deps composeAuthorityServiceDependencies,
) error {
	if ctx == nil || !validComposeAuthorityStateRoot(stateRoot) || !validComposeAuthorityHealthAddress(healthAddress) ||
		deps.loadState == nil || deps.openPostgres == nil || deps.closePostgres == nil || deps.listen == nil ||
		deps.now == nil || deps.withVerifiedState == nil || deps.heartbeat == nil || deps.newTicker == nil {
		return ErrComposeAuthorityLoadState
	}
	state, err := deps.loadState(stateRoot)
	if err != nil {
		return ErrComposeAuthorityLoadState
	}
	if deps.startupGate != nil {
		if err := deps.startupGate(ctx, string(state.DeploymentID)); err != nil {
			return ErrComposeAuthorityBootGate
		}
		current, err := deps.loadState(stateRoot)
		if err != nil || !sameVerifiedComposeAuthorityState(current, state) {
			return ErrComposeAuthorityLoadState
		}
	}
	runtime, err := newComposeAuthorityRuntime(stateRoot, state)
	if err != nil {
		return ErrComposeAuthorityLoadState
	}
	pool, err := deps.openPostgres(ctx, composePostgresEndpoint{
		Host:     composeDatabaseHost,
		Port:     composeDatabasePort,
		Database: composeDatabaseName,
		Role:     composeAuthorityRole,
		Password: state.DatabasePassword(),
	})
	if pool != nil && err != nil {
		deps.closePostgres(pool)
	}
	if err != nil || pool == nil {
		return ErrComposeAuthorityOpenDB
	}
	defer deps.closePostgres(pool)

	listener, err := deps.listen("tcp", healthAddress)
	if err != nil || listener == nil {
		if listener != nil {
			_ = listener.Close()
		}
		return ErrComposeAuthorityListen
	}
	defer listener.Close()
	server := &http.Server{
		Handler:           composeAuthorityHealthHandler(runtime, deps.now),
		ReadHeaderTimeout: 2 * time.Second,
		IdleTimeout:       5 * time.Second,
	}
	serveResult := make(chan error, 1)
	go func() {
		serveResult <- server.Serve(listener)
	}()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	if err := runtime.renew(ctx, pool, deps); err != nil {
		return ErrComposeAuthorityHeartbeat
	}
	ticker := deps.newTicker(composeAuthorityRefreshInterval)
	if ticker == nil {
		return ErrComposeAuthorityHeartbeat
	}
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C():
			if err := runtime.renew(ctx, pool, deps); err != nil {
				return ErrComposeAuthorityHeartbeat
			}
		case serveErr := <-serveResult:
			if errors.Is(serveErr, http.ErrServerClosed) && ctx.Err() != nil {
				return nil
			}
			return ErrComposeAuthorityServe
		}
	}
}

func validComposeAuthorityHealthAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	return err == nil && host == "127.0.0.1" && port != "" && port != "0"
}

func composeAuthorityHealthHandler(runtime *composeAuthorityRuntime, now func() time.Time) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != composeAuthorityHealthPath {
			http.NotFound(response, request)
			return
		}
		if request.Method != http.MethodGet {
			response.Header().Set("Allow", http.MethodGet)
			response.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		response.Header().Set("Cache-Control", "no-store")
		if runtime == nil || now == nil || !runtime.healthyAt(now()) {
			response.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		response.WriteHeader(http.StatusNoContent)
	})
}

func newComposeAuthorityRuntime(root string, baseline recordauthority.VerifiedComposeState) (*composeAuthorityRuntime, error) {
	canonical, err := recordauthority.LoadComposeState(root)
	if err != nil || !sameVerifiedComposeAuthorityState(canonical, baseline) {
		return nil, errors.New("Compose Records authority startup state is invalid")
	}
	return &composeAuthorityRuntime{root: root, baseline: canonical}, nil
}

func (runtime *composeAuthorityRuntime) renew(
	ctx context.Context,
	pool *pgxpool.Pool,
	deps composeAuthorityServiceDependencies,
) error {
	if runtime == nil || pool == nil || deps.loadState == nil || deps.now == nil || deps.withVerifiedState == nil || deps.heartbeat == nil {
		return errors.New("Compose Records authority renewal dependencies are invalid")
	}
	state, err := deps.loadState(runtime.root)
	if err != nil || !sameVerifiedComposeAuthorityState(state, runtime.baseline) {
		return errors.New("Compose Records authority durable state verification failed")
	}
	var expiry time.Time
	err = deps.withVerifiedState(ctx, pool, state, func(current recordauthority.VerifiedComposeState) error {
		// Lock contention and launch verification must not age the command
		// before it reaches PostgreSQL's issue-time check.
		if err := ctx.Err(); err != nil {
			return err
		}
		issuedAt := deps.now()
		var wantExpiry time.Time
		var err error
		if current.MembershipVersion == 2 {
			_, wantExpiry, err = recordauthority.MarshalMembershipHeartbeatCommandV2(current, issuedAt)
		} else {
			_, wantExpiry, err = recordauthority.MarshalMembershipHeartbeatCommandV1(current, issuedAt)
		}
		if err != nil {
			return err
		}
		got, err := deps.heartbeat(ctx, pool, current, issuedAt)
		if err != nil || !got.Equal(wantExpiry) {
			return ErrComposeAuthorityHeartbeat
		}
		expiry = wantExpiry
		return nil
	})
	// The guard also verifies its identity after the callback returns.
	if err != nil || expiry.IsZero() {
		return ErrComposeAuthorityHeartbeat
	}
	runtime.mu.Lock()
	runtime.expiresAt = expiry
	runtime.mu.Unlock()
	return nil
}

func (runtime *composeAuthorityRuntime) healthyAt(now time.Time) bool {
	if runtime == nil {
		return false
	}
	runtime.mu.RLock()
	expiresAt := runtime.expiresAt
	runtime.mu.RUnlock()
	return !expiresAt.IsZero() && now.Before(expiresAt)
}

func sameVerifiedComposeAuthorityState(left, right recordauthority.VerifiedComposeState) bool {
	if left.DeploymentID != right.DeploymentID || left.DatabasePassword() != right.DatabasePassword() ||
		left.MembershipVersion != right.MembershipVersion || (left.MembershipRotation == nil) != (right.MembershipRotation == nil) ||
		len(left.Memberships) != len(right.Memberships) {
		return false
	}
	leftRecovery, leftRecovered := left.RecoveryCredentialBinding()
	rightRecovery, rightRecovered := right.RecoveryCredentialBinding()
	if leftRecovered != rightRecovered || leftRecovery != rightRecovery {
		return false
	}
	if left.MembershipRotation != nil && *left.MembershipRotation != *right.MembershipRotation {
		return false
	}
	for index := range left.Memberships {
		if left.Memberships[index] != right.Memberships[index] {
			return false
		}
	}
	leftCommand, leftErr := left.ActivationCommand.MarshalBinary()
	rightCommand, rightErr := right.ActivationCommand.MarshalBinary()
	return leftErr == nil && rightErr == nil && bytes.Equal(leftCommand, rightCommand)
}
