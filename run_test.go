package fedimatch_test

import (
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/exiguus/fedimatch"
)

const (
	// serverStartTimeout bounds the wait for the HTTP server to accept
	// requests after Run started it.
	serverStartTimeout = 10 * time.Second
	// signalTimeout bounds the retry loop that signals the own process
	// until Run shuts down.
	signalTimeout = 10 * time.Second
	// runReturnTimeout bounds the wait for Run to return in the occupied
	// port scenario.
	runReturnTimeout = 5 * time.Second
	// pollInterval pauses between health polls while the server starts.
	pollInterval = 20 * time.Millisecond
	// pollRequestTimeout bounds a single health poll request.
	pollRequestTimeout = 2 * time.Second
	// signalRetryInterval pauses between SIGTERM attempts, so a signal sent
	// before Run registered its handler is retried.
	signalRetryInterval = 50 * time.Millisecond
)

// runOccupiedPort drives Run on a port that is already held open, so
// ListenAndServe fails and Run returns the wrapped listen error.
func runOccupiedPort(t *testing.T) {
	t.Helper()
	listener, listenErr := net.Listen("tcp", ":0")
	if listenErr != nil {
		t.Fatalf("listen on probe port: %v", listenErr)
	}
	defer func() { _ = listener.Close() }()
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected probe address type %T", listener.Addr())
	}
	cfg := testConfig(t.TempDir())
	cfg.Web.Port = strconv.Itoa(tcpAddr.Port)
	runDone := make(chan error, 1)
	go func() {
		runDone <- fedimatch.Run(cfg, fedimatch.DiscardLoggerForTest())
	}()
	select {
	case runErr := <-runDone:
		if runErr == nil || !strings.Contains(runErr.Error(), "listen and serve") {
			t.Errorf("expected listen and serve error, got %v", runErr)
		}
	case <-time.After(runReturnTimeout):
		t.Fatal("Run did not return for an occupied port")
	}
}

// waitForHealth polls the health endpoint until the server answers with
// 200 OK, failing when Run returns early or the deadline passes.
func waitForHealth(t *testing.T, client *http.Client, healthURL string, serveDone <-chan error) {
	t.Helper()
	deadline := time.Now().Add(serverStartTimeout)
	for time.Now().Before(deadline) {
		response, getErr := client.Get(healthURL)
		if getErr == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
		select {
		case earlyErr := <-serveDone:
			t.Fatalf("Run returned before serving: %v", earlyErr)
		default:
		}
		time.Sleep(pollInterval)
	}
	t.Fatal("server did not start within the deadline")
}

// signalUntilShutdown sends SIGTERM to the own process until Run returns,
// retrying so a signal sent before Run registered its handler is not lost.
func signalUntilShutdown(t *testing.T, process *os.Process, serveDone <-chan error) {
	t.Helper()
	deadline := time.Now().Add(signalTimeout)
	for time.Now().Before(deadline) {
		if sigErr := process.Signal(syscall.SIGTERM); sigErr != nil {
			t.Fatalf("send SIGTERM: %v", sigErr)
		}
		select {
		case shutdownErr := <-serveDone:
			if shutdownErr != nil {
				t.Errorf("expected clean shutdown, got %v", shutdownErr)
			}
			return
		case <-time.After(signalRetryInterval):
		}
	}
	t.Fatal("Run did not shut down after SIGTERM")
}

// runGracefulShutdown starts Run on a free port, waits for the health
// endpoint and then signals the own process until Run shuts down cleanly.
func runGracefulShutdown(t *testing.T) {
	t.Helper()
	probe, probeErr := net.Listen("tcp", ":0")
	if probeErr != nil {
		t.Fatalf("listen on probe port: %v", probeErr)
	}
	probeAddr, addrOK := probe.Addr().(*net.TCPAddr)
	if !addrOK {
		t.Fatalf("unexpected probe address type %T", probe.Addr())
	}
	freePort := probeAddr.Port
	if closeErr := probe.Close(); closeErr != nil {
		t.Fatalf("close probe listener: %v", closeErr)
	}
	cfg := testConfig(t.TempDir())
	cfg.Web.Port = strconv.Itoa(freePort)
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- fedimatch.Run(cfg, fedimatch.DiscardLoggerForTest())
	}()
	client := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true},
		Timeout:   pollRequestTimeout,
	}
	healthURL := "http://127.0.0.1:" + strconv.Itoa(freePort) + "/healthz"
	waitForHealth(t, client, healthURL, serveDone)
	process, procErr := os.FindProcess(os.Getpid())
	if procErr != nil {
		t.Fatalf("find own process: %v", procErr)
	}
	signalUntilShutdown(t, process, serveDone)
}

// TestRun covers Run hermetically in two sequential phases: an occupied
// port makes ListenAndServe fail, and a free port serves until SIGTERM
// triggers the graceful shutdown. The phases share one test function
// because signals are process-wide: a parallel test sending SIGTERM could
// land in the other phase's select and change its outcome. The signal
// safety net registered below suppresses the default termination while the
// test runs, so a signal that arrives before Run registered its own
// handler cannot kill the test binary.
func TestRun(t *testing.T) {
	t.Parallel()
	testSignals := make(chan os.Signal, 1)
	signal.Notify(testSignals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(testSignals)
	runOccupiedPort(t)
	runGracefulShutdown(t)
}
