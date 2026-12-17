package ocr

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	helperEnvMode        = "INFISHOT_OCR_HELPER"
	helperEnvIdleMS      = "INFISHOT_OCR_HELPER_IDLE_MS"
	helperEnvCrashOnce   = "INFISHOT_OCR_HELPER_CRASH_ONCE_FILE"
	helperEnvAlwaysCrash = "INFISHOT_OCR_HELPER_ALWAYS_CRASH"
	helperEnvSpawnLog    = "INFISHOT_OCR_HELPER_SPAWN_LOG"
	helperEnvHangMS      = "INFISHOT_OCR_HELPER_HANG_MS"
	helperEnvIgnoreEOF   = "INFISHOT_OCR_HELPER_IGNORE_EOF"
)

// TestHelperProcess is not a real unit test; it is invoked as a subprocess by
// worker tests to exercise the real stdin/stdout protocol and process
// lifecycle without relying on the main binary or Vision.framework.
func TestHelperProcess(t *testing.T) {
	if os.Getenv(helperEnvMode) != "1" {
		return
	}

	if logPath := os.Getenv(helperEnvSpawnLog); logPath != "" {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
		}
	}

	if os.Getenv(helperEnvIgnoreEOF) == "1" {
		// Intentionally block ignoring stdin EOF to test force-kill fallback.
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}

	idleTimeout := 5 * time.Second
	if msStr := os.Getenv(helperEnvIdleMS); msStr != "" {
		if ms, err := strconv.Atoi(msStr); err == nil {
			idleTimeout = time.Duration(ms) * time.Millisecond
		}
	}

	err := runWorker(os.Stdin, os.Stdout, idleTimeout, func(img []byte, langs []string) (Result, error) {
		if os.Getenv(helperEnvAlwaysCrash) == "1" {
			os.Exit(42)
		}
		if marker := os.Getenv(helperEnvCrashOnce); marker != "" {
			if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
				_ = os.WriteFile(marker, []byte("crashed"), 0o644)
				os.Exit(42)
			}
		}
		if msStr := os.Getenv(helperEnvHangMS); msStr != "" {
			if ms, err := strconv.Atoi(msStr); err == nil && ms > 0 {
				time.Sleep(time.Duration(ms) * time.Millisecond)
			}
		}
		switch string(img) {
		case "TRIGGER_UNSUPPORTED":
			return Result{}, ErrUnsupported
		case "TRIGGER_APP_ERROR":
			return Result{}, errors.New("ocr: simulated decode error")
		}
		return Result{
			Lines: []Line{{
				Text:       fmt.Sprintf("pid=%d len=%d langs=%s", os.Getpid(), len(img), strings.Join(langs, ",")),
				Confidence: 0.95,
				Box:        Rect{X: 0.1, Y: 0.2, W: 0.5, H: 0.1},
			}},
		}, nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper worker error: %v\n", err)
		os.Exit(1)
	}
	os.Exit(0)
}

func helperCmdFactory(extraEnv ...string) func() (*exec.Cmd, error) {
	return func() (*exec.Cmd, error) {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(exe, "-test.run=^TestHelperProcess$")
		cmd.Env = append(os.Environ(), helperEnvMode+"=1")
		cmd.Env = append(cmd.Env, extraEnv...)
		return cmd, nil
	}
}

func parseHelperPID(t *testing.T, text string) int {
	t.Helper()
	fields := strings.Fields(text)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "pid=") {
		t.Fatalf("unexpected helper response %q", text)
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(fields[0], "pid="))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid pid in %q: %v", text, err)
	}
	return pid
}

func TestWorkerFramingRoundTripAndLimits(t *testing.T) {
	var buf bytes.Buffer
	rawImg := []byte{0x89, 'P', 'N', 'G', 0x00, 0xFF, 0x0A, 0x0D, 0x7F}
	wantReq := workerRequest{Languages: []string{"zh-Hans", "en-US"}}
	if err := writeRequest(&buf, wantReq, rawImg); err != nil {
		t.Fatalf("writeRequest: %v", err)
	}
	gotReq, gotImg, err := readRequest(&buf)
	if err != nil {
		t.Fatalf("readRequest: %v", err)
	}
	if strings.Join(gotReq.Languages, ",") != "zh-Hans,en-US" {
		t.Fatalf("languages = %v, want %v", gotReq.Languages, wantReq.Languages)
	}
	if !bytes.Equal(gotImg, rawImg) {
		t.Fatalf("image bytes = %x, want %x", gotImg, rawImg)
	}

	// Clean EOF at next frame boundary.
	if _, _, err := readRequest(&buf); !errors.Is(err, io.EOF) {
		t.Fatalf("second readRequest err = %v, want io.EOF", err)
	}

	// Response round-trip.
	wantResp := workerResponse{
		Result: Result{Lines: []Line{{
			Text:       "hello 中文",
			Confidence: 0.88,
			Box:        Rect{X: 0.1, Y: 0.2, W: 0.3, H: 0.4},
		}}},
		Unsupported: true,
		Error:       ErrUnsupported.Error(),
	}
	buf.Reset()
	if err := writeResponse(&buf, wantResp); err != nil {
		t.Fatalf("writeResponse: %v", err)
	}
	gotResp, err := readResponse(&buf)
	if err != nil {
		t.Fatalf("readResponse: %v", err)
	}
	if gotResp.Error != wantResp.Error || gotResp.Unsupported != wantResp.Unsupported || len(gotResp.Result.Lines) != 1 || gotResp.Result.Lines[0] != wantResp.Result.Lines[0] {
		t.Fatalf("got response %+v, want %+v", gotResp, wantResp)
	}

	// Oversized header / image / response length rejection prevents huge allocations.
	var bad [4]byte
	binary.BigEndian.PutUint32(bad[:], maxHeaderBytes+1)
	if _, _, err := readRequest(bytes.NewReader(bad[:])); err == nil {
		t.Fatal("readRequest accepted oversized header length")
	}

	binary.BigEndian.PutUint32(bad[:], maxResponseBytes+1)
	if _, err := readResponse(bytes.NewReader(bad[:])); err == nil {
		t.Fatal("readResponse accepted oversized response length")
	}

	var oversizedImgFrame bytes.Buffer
	hdr := []byte(`{}`)
	binary.BigEndian.PutUint32(bad[:], uint32(len(hdr)))
	oversizedImgFrame.Write(bad[:])
	oversizedImgFrame.Write(hdr)
	binary.BigEndian.PutUint32(bad[:], maxImageBytes+1)
	oversizedImgFrame.Write(bad[:])
	if _, _, err := readRequest(&oversizedImgFrame); err == nil {
		t.Fatal("readRequest accepted oversized image length")
	}
}

func TestWorkerReusesPIDAcrossSequentialAndConcurrentRequests(t *testing.T) {
	c := NewClient(WithExecCmd(helperCmdFactory(helperEnvIdleMS + "=5000")))
	t.Cleanup(c.Close)

	res1, err := c.Recognize([]byte("img-one"), "zh-Hans", "en-US")
	if err != nil {
		t.Fatalf("first Recognize: %v", err)
	}
	wantText1 := fmt.Sprintf("pid=%d len=7 langs=zh-Hans,en-US", parseHelperPID(t, res1.Text()))
	if res1.Text() != wantText1 {
		t.Fatalf("res1 = %q, want %q", res1.Text(), wantText1)
	}
	pid1 := parseHelperPID(t, res1.Text())

	res2, err := c.Recognize([]byte("second-image"), "en-US")
	if err != nil {
		t.Fatalf("second Recognize: %v", err)
	}
	if pid2 := parseHelperPID(t, res2.Text()); pid2 != pid1 {
		t.Fatalf("sequential requests spawned new worker: pid1=%d pid2=%d", pid1, pid2)
	}

	// Fan out concurrent requests: all must queue onto and share the same warm worker.
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	pids := make(chan int, workers)
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			payload := fmt.Appendf(nil, "payload-%02d", i)
			res, err := c.Recognize(payload, "zh-Hans")
			if err != nil {
				errs <- err
				return
			}
			pids <- parseHelperPID(t, res.Text())
		}(i)
	}
	wg.Wait()
	close(errs)
	close(pids)
	for err := range errs {
		t.Fatalf("concurrent Recognize failed: %v", err)
	}
	for pid := range pids {
		if pid != pid1 {
			t.Fatalf("concurrent request used different worker pid=%d, want %d", pid, pid1)
		}
	}
}

func TestWorkerIdleTimeoutExitsAndRespawnsNewPID(t *testing.T) {
	c := NewClient(WithExecCmd(helperCmdFactory(helperEnvIdleMS + "=150")))
	t.Cleanup(c.Close)

	res1, err := c.Recognize([]byte("first"))
	if err != nil {
		t.Fatalf("first Recognize: %v", err)
	}
	pid1 := parseHelperPID(t, res1.Text())

	c.procMu.Lock()
	p1 := c.proc
	c.procMu.Unlock()
	if p1 == nil {
		t.Fatal("expected live worker after first request")
	}

	select {
	case <-p1.done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not exit after 150ms idle timeout")
	}
	if p1.waitErr != nil {
		t.Fatalf("worker exited with error on idle timeout: %v", p1.waitErr)
	}

	res2, err := c.Recognize([]byte("second"))
	if err != nil {
		t.Fatalf("second Recognize after idle exit: %v", err)
	}
	pid2 := parseHelperPID(t, res2.Text())
	if pid2 == pid1 {
		t.Fatalf("expected new worker PID after idle exit, still got %d", pid1)
	}
}

func TestWorkerCrashRecoveryAndRetryLimit(t *testing.T) {
	t.Run("crash_once_recovers", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "crashed-once")
		c := NewClient(
			WithExecCmd(helperCmdFactory(
				helperEnvIdleMS+"=5000",
				helperEnvCrashOnce+"="+marker,
			)),
			WithRetryBackoff(10*time.Millisecond),
		)
		t.Cleanup(c.Close)

		res, err := c.Recognize([]byte("recover-me"))
		if err != nil {
			t.Fatalf("Recognize did not recover from single crash: %v", err)
		}
		if !strings.Contains(res.Text(), "len=10") {
			t.Fatalf("unexpected response after recovery: %q", res.Text())
		}
	})

	t.Run("always_crash_stops_after_one_retry", func(t *testing.T) {
		spawnLog := filepath.Join(t.TempDir(), "spawns.log")
		c := NewClient(
			WithExecCmd(helperCmdFactory(
				helperEnvAlwaysCrash+"=1",
				helperEnvSpawnLog+"="+spawnLog,
			)),
			WithRetryBackoff(10*time.Millisecond),
		)
		t.Cleanup(c.Close)

		if _, err := c.Recognize([]byte("boom")); err == nil {
			t.Fatal("Recognize succeeded despite worker always crashing")
		}
		raw, err := os.ReadFile(spawnLog)
		if err != nil {
			t.Fatalf("read spawn log: %v", err)
		}
		lines := strings.Fields(string(raw))
		if len(lines) != 2 {
			t.Fatalf("spawn count = %d, want 2 (1 initial + 1 retry)", len(lines))
		}
	})

	t.Run("app_errors_preserve_sentinel_and_keep_worker_alive", func(t *testing.T) {
		c := NewClient(WithExecCmd(helperCmdFactory(helperEnvIdleMS + "=5000")))
		t.Cleanup(c.Close)

		res1, err := c.Recognize([]byte("warm"))
		if err != nil {
			t.Fatalf("warm Recognize: %v", err)
		}
		pid1 := parseHelperPID(t, res1.Text())

		if _, err := c.Recognize([]byte("TRIGGER_UNSUPPORTED")); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("err = %v, want ErrUnsupported", err)
		}
		if _, err := c.Recognize([]byte("TRIGGER_APP_ERROR")); err == nil || !strings.Contains(err.Error(), "simulated decode error") {
			t.Fatalf("err = %v, want simulated decode error", err)
		}

		res2, err := c.Recognize([]byte("still-warm"))
		if err != nil {
			t.Fatalf("post-error Recognize: %v", err)
		}
		if pid2 := parseHelperPID(t, res2.Text()); pid2 != pid1 {
			t.Fatalf("app error restarted worker: pid1=%d pid2=%d", pid1, pid2)
		}
	})
}

func TestWorkerCloseReapsCleanly(t *testing.T) {
	t.Run("graceful_close", func(t *testing.T) {
		// Use a generous close timeout so Go's -race TSan atexit (~1s on
		// macOS) never races with the graceful exit assertion.
		c := NewClient(
			WithExecCmd(helperCmdFactory(helperEnvIdleMS+"=30000")),
			WithCloseTimeout(3*time.Second),
		)
		if _, err := c.Recognize([]byte("hello")); err != nil {
			t.Fatalf("Recognize: %v", err)
		}
		c.procMu.Lock()
		p := c.proc
		c.procMu.Unlock()
		if p == nil {
			t.Fatal("expected active worker")
		}

		c.Close()

		select {
		case <-p.done:
		case <-time.After(time.Second):
			t.Fatal("worker not reaped after Close")
		}
		if p.cmd.ProcessState == nil || !p.cmd.ProcessState.Exited() {
			t.Fatalf("expected reaped exited process, state=%v", p.cmd.ProcessState)
		}
		if p.waitErr != nil {
			t.Fatalf("graceful close returned wait error: %v", p.waitErr)
		}
		c.procMu.Lock()
		stillPresent := c.proc != nil
		c.procMu.Unlock()
		if stillPresent {
			t.Fatal("client kept stale proc reference after Close")
		}
	})

	t.Run("package_CloseWorker", func(t *testing.T) {
		orig := defaultClient
		testClient := NewClient(
			WithExecCmd(helperCmdFactory(helperEnvIdleMS+"=30000")),
			WithCloseTimeout(3*time.Second),
		)
		defaultClient = testClient
		SetInProcessForTest(false)
		t.Cleanup(func() {
			testClient.Close()
			defaultClient = orig
		})

		if _, err := Recognize([]byte("via-default-client")); err != nil {
			t.Fatalf("Recognize via defaultClient: %v", err)
		}
		testClient.procMu.Lock()
		p := testClient.proc
		testClient.procMu.Unlock()
		if p == nil {
			t.Fatal("expected defaultClient worker")
		}

		CloseWorker()

		select {
		case <-p.done:
		case <-time.After(time.Second):
			t.Fatal("CloseWorker did not reap defaultClient worker")
		}
		if p.waitErr != nil {
			t.Fatalf("CloseWorker waitErr = %v, want nil", p.waitErr)
		}
	})

	t.Run("force_kill_hung_worker", func(t *testing.T) {
		c := NewClient(
			WithExecCmd(helperCmdFactory(helperEnvIgnoreEOF+"=1")),
			WithCloseTimeout(150*time.Millisecond),
		)
		p, _, err := c.ensureWorker()
		if err != nil {
			t.Fatalf("ensureWorker: %v", err)
		}

		start := time.Now()
		c.Close()
		elapsed := time.Since(start)

		select {
		case <-p.done:
		case <-time.After(time.Second):
			t.Fatal("hung worker not reaped")
		}
		// A SIGKILL-reaped process has ProcessState populated with ExitCode() == -1
		// (WIFSIGNALED rather than WIFEXITED).
		if p.cmd.ProcessState == nil || p.waitErr == nil {
			t.Fatalf("expected reaped signal-killed process, state=%v err=%v", p.cmd.ProcessState, p.waitErr)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("force-kill Close took too long: %s", elapsed)
		}
	})
}

func TestWorkerExitsCleanlyOnStdinEOF(t *testing.T) {
	cmd, err := helperCmdFactory(helperEnvIdleMS + "=30000")()
	if err != nil {
		t.Fatalf("build helper cmd: %v", err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = inR
	cmd.Stdout = outW
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = inR.Close()
	_ = outW.Close()
	defer outR.Close()

	if err := writeRequest(inW, workerRequest{Languages: []string{"en-US"}}, []byte("ping")); err != nil {
		t.Fatalf("writeRequest: %v", err)
	}
	resp, err := readResponse(outR)
	if err != nil {
		t.Fatalf("readResponse: %v", err)
	}
	if !strings.Contains(resp.Result.Text(), "len=4") {
		t.Fatalf("unexpected resp: %+v", resp)
	}

	// Simulate parent closing stdin (or parent dying via SIGKILL).
	_ = inW.Close()

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	select {
	case err := <-waitCh:
		if err != nil {
			t.Fatalf("worker exited with error on stdin EOF: %v", err)
		}
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("worker did not exit promptly after stdin EOF")
	}
}

func TestWorkerRequestTimeoutKillsAndReaps(t *testing.T) {
	// First launch hangs on request; second launch responds immediately.
	marker := filepath.Join(t.TempDir(), "slow-once")
	c := NewClient(
		WithExecCmd(func() (*exec.Cmd, error) {
			if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
				_ = os.WriteFile(marker, []byte("slow"), 0o644)
				return helperCmdFactory(helperEnvHangMS + "=5000")()
			}
			return helperCmdFactory(helperEnvIdleMS + "=5000")()
		}),
		WithRequestTimeout(150*time.Millisecond),
	)
	t.Cleanup(c.Close)

	if _, err := c.Recognize([]byte("slow")); err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("expected timeout error, got %v", err)
	}
	// Subsequent request should transparently spawn a healthy worker.
	res, err := c.Recognize([]byte("fast"))
	if err != nil {
		t.Fatalf("Recognize after timeout: %v", err)
	}
	if !strings.Contains(res.Text(), "len=4") {
		t.Fatalf("unexpected response: %q", res.Text())
	}
}
