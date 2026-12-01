package argocd

import (
	"context"
	"github.com/broadinstitute/thelma/internal/thelma/app/config"
	statemocks "github.com/broadinstitute/thelma/internal/thelma/state/api/terra/mocks"
	"github.com/broadinstitute/thelma/internal/thelma/utils/shell"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

const fakeArgocdHost = "fake-argo.com"
const fakeIapToken = "fake-iap-token"
const fakeToken = "fake-token"

func Test_releaseSelector(t *testing.T) {
	samDev := statemocks.NewRelease(t)
	samDev.EXPECT().IsAppRelease().Return(true)
	samDev.EXPECT().Name().Return("sam")

	dev := statemocks.NewEnvironment(t)
	dev.EXPECT().Name().Return("dev")
	samDev.EXPECT().Destination().Return(dev)

	yaleTerraDev := statemocks.NewRelease(t)
	yaleTerraDev.EXPECT().IsAppRelease().Return(false)
	yaleTerraDev.EXPECT().Name().Return("yale")

	terraDev := statemocks.NewCluster(t)
	terraDev.EXPECT().Name().Return("terra-dev")
	yaleTerraDev.EXPECT().Destination().Return(terraDev)

	assert.Equal(t, map[string]string{"app": "sam", "env": "dev"}, releaseSelector(samDev))
	assert.Equal(t, map[string]string{"release": "yale", "cluster": "terra-dev", "type": "cluster"}, releaseSelector(yaleTerraDev))
}

func Test_joinSelector(t *testing.T) {
	assert.Equal(t, "a=b,c=d,x=y", joinSelector(map[string]string{"x": "y", "a": "b", "c": "d"}))
}

func Test_SyncRelease(t *testing.T) {
	// TODO we should add more test cases with different options and config parameters
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd

	dev := statemocks.NewEnvironment(t)
	dev.EXPECT().Name().Return("dev")

	leonardoDev := statemocks.NewAppRelease(t)
	leonardoDev.EXPECT().Destination().Return(dev)
	leonardoDev.EXPECT().Name().Return("leonardo")
	leonardoDev.EXPECT().IsAppRelease().Return(true)
	leonardoDev.EXPECT().TerraHelmfileRef().Return("HEAD")

	// check for legacy configs app
	_mocks.expectCmd("app", "list", "--output", "name", "--selector", "app=leonardo,env=dev").
		WithStdout("argocd/leonardo-configs-dev\nargocd/leonardo-dev\n")

	// sync legacy configs app
	_mocks.expectCmd("app", "set", "leonardo-configs-dev", "--revision", "dev", "--validate=false")

	_mocks.expectCmd("app", "diff", "leonardo-configs-dev", "--hard-refresh").Exits(1) // non-zero indicates a diff was detected

	_mocks.expectCmd("app", "wait", "leonardo-configs-dev", "--operation", "--timeout", "900")

	_mocks.expectCmd("app", "sync", "leonardo-configs-dev", "--retry-limit", "4", "--prune", "--timeout", "900")

	_mocks.expectCmd("app", "wait", "leonardo-configs-dev", "--timeout", "900", "--health")

	// sync primary app
	_mocks.expectCmd("app", "set", "leonardo-dev", "--revision", "HEAD", "--validate=false")

	_mocks.expectCmd("app", "diff", "leonardo-dev", "--hard-refresh").Exits(1) // non-zero indicates a diff was detected

	_mocks.expectCmd("app", "wait", "leonardo-dev", "--operation", "--timeout", "900")

	_mocks.expectCmd("app", "sync", "leonardo-dev", "--retry-limit", "4", "--prune", "--timeout", "900")

	_mocks.expectCmd("app", "wait", "leonardo-dev", "--timeout", "900", "--health")

	// restart deployments
	_mocks.expectCmd("app", "actions", "list", "--kind=Deployment", "leonardo-dev")

	_mocks.expectCmd("app", "actions", "run", "--kind=Deployment", "leonardo-dev", "restart", "--all")

	_mocks.expectCmd("app", "wait", "leonardo-dev", "--timeout", "900", "--health")

	require.NoError(t, _argocd.SyncRelease(leonardoDev))
}

func Test_RefreshRelease(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd

	dev := statemocks.NewEnvironment(t)
	dev.EXPECT().Name().Return("dev")

	leonardoDev := statemocks.NewAppRelease(t)
	leonardoDev.EXPECT().Destination().Return(dev)
	leonardoDev.EXPECT().Name().Return("leonardo")
	leonardoDev.EXPECT().IsAppRelease().Return(true)
	leonardoDev.EXPECT().TerraHelmfileRef().Return("HEAD")

	// check for legacy configs app
	_mocks.expectCmd("app", "list", "--output", "name", "--selector", "app=leonardo,env=dev").
		WithStdout("argocd/leonardo-configs-dev\nargocd/leonardo-dev\n")

	// sync legacy configs app
	_mocks.expectCmd("app", "set", "leonardo-configs-dev", "--revision", "dev", "--validate=false")

	_mocks.expectCmd("app", "diff", "leonardo-configs-dev", "--hard-refresh").Exits(1) // non-zero indicates a diff was detected

	// sync primary app
	_mocks.expectCmd("app", "set", "leonardo-dev", "--revision", "HEAD", "--validate=false")

	_mocks.expectCmd("app", "diff", "leonardo-dev", "--hard-refresh").Exits(1) // non-zero indicates a diff was detected

	require.NoError(t, _argocd.SyncRelease(leonardoDev, func(options *SyncOptions) {
		options.NeverSync = true
		options.WaitHealthy = false
		options.SkipLegacyConfigsRestart = true
	}))
}

func Test_ensureLoggedIn(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd

	_mocks.expectCmd("account", "get-user-info", "--output", "yaml").WithStdout("loggedIn: true")
	require.NoError(t, _argocd.ensureLoggedIn())
}

func Test_setRef(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd

	_mocks.expectCmd("app", "set", "fake-app", "--revision", "main", "--validate=false")
	require.NoError(t, _argocd.setRef("fake-app", "main"))
}

func Test_isRetryableError(t *testing.T) {
	testCases := []struct {
		msg string
		exp bool
	}{
		{
			msg: "is retryable",
			exp: true,
		},
		{
			msg: "rpc error: code = Canceled desc = context canceled",
			exp: false,
		},
		{
			msg: "rpc error: code = FailedPrecondition desc = another operation is already in progress",
			exp: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.msg, func(t *testing.T) {
			err := &shell.ExitError{Stderr: tc.msg}
			assert.Equal(t, tc.exp, isRetryableError(err))
		})
	}
}

const syncConflictStderr = "rpc error: code = FailedPrecondition desc = another operation is already in progress"

func Test_sync_WaitsForConflictingOperationAndRetries(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd
	_argocd.cfg.SyncConflictRetryInterval = 0

	// the first two syncs fail because another operation is in progress
	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr(syncConflictStderr).Exits(20).Once()
	_mocks.expectCmd("app", "wait", "consent-dev", "--operation", "--timeout", "900").Once()
	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr(syncConflictStderr).Exits(20).Once()
	_mocks.expectCmd("app", "wait", "consent-dev", "--operation", "--timeout", "900").Once()
	// the third sync is successful
	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").Once()

	require.NoError(t, _argocd.sync("consent-dev", SyncOptions{}))
}

func Test_sync_ConflictLimitStartsAtFirstConflict(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd
	_argocd.cfg.SyncConflictRetryInterval = 0
	_argocd.cfg.SyncConflictTimeoutSeconds = 2

	// the first sync takes longer than the limit before it fails with the conflict. The limit must start at the
	// conflict, so Thelma still waits and syncs again.
	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr(syncConflictStderr).Exits(20).After(3 * time.Second)
	_mocks.expectCmd("app", "wait", "consent-dev", "--operation", "--timeout", "900").Once()
	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").Once()

	require.NoError(t, _argocd.sync("consent-dev", SyncOptions{}))
}

func Test_sync_ConflictTimeout(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd
	_argocd.cfg.SyncConflictRetryInterval = 0
	_argocd.cfg.SyncConflictTimeoutSeconds = 0

	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr(syncConflictStderr).Exits(20).Once()

	err := _argocd.sync("consent-dev", SyncOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out after 0 seconds waiting for another operation on consent-dev to complete")
	assert.Contains(t, err.Error(), "another operation is already in progress")
}

func Test_sync_ConflictTimeoutDuringPause(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd
	// the pause is longer than the limit, so the limit ends during the pause
	_argocd.cfg.SyncConflictRetryInterval = time.Hour
	// use a limit that is long enough for the mock calls on a slow machine
	_argocd.cfg.SyncConflictTimeoutSeconds = 5

	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr(syncConflictStderr).Exits(20).Once()
	_mocks.expectCmd("app", "wait", "consent-dev", "--operation", "--timeout", "900").Once()
	// no second sync is expected: Thelma must not start a sync after the limit ends

	start := time.Now()
	err := _argocd.sync("consent-dev", SyncOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out after 5 seconds waiting for another operation on consent-dev to complete")
	assert.Less(t, time.Since(start), 30*time.Second, "pause must not continue past the limit")
}

func Test_sync_ConflictThenTransportErrorDoesNotRetryPastLimit(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd
	_argocd.cfg.SyncConflictRetryInterval = 0
	// use a limit that is long enough for the mock calls on a slow machine, but shorter than the retry backoff
	_argocd.cfg.SyncConflictTimeoutSeconds = 5

	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr(syncConflictStderr).Exits(20).Once()
	_mocks.expectCmd("app", "wait", "consent-dev", "--operation", "--timeout", "900").Once()
	// the second sync starts before the limit, but fails with a retryable transport error. The retry backoff
	// (10 seconds) is longer than the limit, so no third sync is expected.
	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr("rpc error: code = Unavailable desc = connection refused").Exits(20).Once()

	start := time.Now()
	err := _argocd.sync("consent-dev", SyncOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out after 5 seconds waiting for another operation on consent-dev to complete")
	assert.Contains(t, err.Error(), "connection refused")
	assert.Less(t, time.Since(start), 9*time.Second, "retry backoff must not continue past the limit")
}

func Test_sync_ConflictWaitTransportErrorDoesNotRetryPastLimit(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd
	_argocd.cfg.SyncConflictRetryInterval = 0
	// use a limit that is long enough for the mock calls on a slow machine, but shorter than the retry backoff
	_argocd.cfg.SyncConflictTimeoutSeconds = 5

	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr(syncConflictStderr).Exits(20).Once()
	// the wait fails with a retryable transport error. The retry backoff (10 seconds) is longer than the limit, so
	// no second wait is expected.
	_mocks.expectCmd("app", "wait", "consent-dev", "--operation", "--timeout", "900").
		WithStderr("rpc error: code = Unavailable desc = connection refused").Exits(20).Once()

	start := time.Now()
	err := _argocd.sync("consent-dev", SyncOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out after 5 seconds waiting for another operation on consent-dev to complete")
	assert.Contains(t, err.Error(), "connection refused")
	assert.Less(t, time.Since(start), 9*time.Second, "wait retries must not continue past the limit")
}

func Test_runCommandWithRetriesContext_DoesNotStartAfterContextEnds(t *testing.T) {
	_mocks := setupMocks(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// no command is expected
	err := _mocks.argocd.runCommandWithRetriesContext(ctx, []string{"app", "sync", "consent-dev"})
	var stopped *retriesStoppedError
	require.ErrorAs(t, err, &stopped)
	assert.ErrorIs(t, stopped.lastErr, context.Canceled)
}

func Test_sync_ConflictWaitTimeout(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd
	_argocd.cfg.SyncConflictRetryInterval = 0

	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr(syncConflictStderr).Exits(20).Once()
	// the wait times out; argocd reports this as a canceled context, which is not retried
	_mocks.expectCmd("app", "wait", "consent-dev", "--operation", "--timeout", "900").
		WithStderr("rpc error: code = Canceled desc = context canceled").Exits(20).Once()

	err := _argocd.sync("consent-dev", SyncOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to wait for in-progress operation on consent-dev to complete (timeout 900 seconds)")
}

func Test_sync_OtherErrorIsNotTreatedAsConflict(t *testing.T) {
	_mocks := setupMocks(t)
	_argocd := _mocks.argocd

	_mocks.expectCmd("app", "sync", "consent-dev", "--retry-limit", "4", "--prune", "--timeout", "900").
		WithStderr("rpc error: code = PermissionDenied desc = permission denied").Exits(20).Once()

	err := _argocd.sync("consent-dev", SyncOptions{})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "timed out")
}

type mocks struct {
	fakeIapToken string
	fakeToken    string
	fakeHost     string
	argocd       *argocd
	runner       *shell.MockRunner
}

func (m *mocks) expectCmd(args ...string) *shell.Call {
	_args := []string{"--header", "Proxy-Authorization: Bearer " + m.fakeIapToken, "--grpc-web"}
	_args = append(_args, args...)

	return m.runner.ExpectCmd(shell.Command{
		Prog: prog,
		Args: _args,
		Env:  []string{envVars.server + "=" + m.fakeHost, envVars.token + "=" + m.fakeToken},
	})
}

func setupMocks(t *testing.T) *mocks {
	iapToken := fakeIapToken
	token := fakeToken
	host := fakeArgocdHost

	testConfig, err := config.NewTestConfig(t, map[string]interface{}{
		"argocd.host": host,
	})
	require.NoError(t, err)

	mockRunner := shell.DefaultMockRunner()
	mockRunner.Test(t)
	// fail the test if an expected command did not run
	t.Cleanup(func() { mockRunner.AssertExpectations(t) })

	var cfg argocdConfig
	err = testConfig.Unmarshal(configPrefix, &cfg)
	require.NoError(t, err)

	_argocd := &argocd{
		runner:   mockRunner,
		cfg:      cfg,
		iapToken: iapToken,
		token:    token,
	}

	return &mocks{
		fakeIapToken: iapToken,
		fakeToken:    token,
		fakeHost:     host,
		argocd:       _argocd,
		runner:       mockRunner,
	}
}
