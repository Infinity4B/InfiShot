package ocr

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultRequestTimeout allows cold-starting the macOS Vision model on
	// first run, which can exceed 15 seconds.
	DefaultRequestTimeout = 60 * time.Second
	// DefaultCloseTimeout is how long CloseWorker waits for a worker to exit
	// after closing its stdin before forcefully killing it.
	DefaultCloseTimeout = time.Second

	defaultRetryBackoff = 25 * time.Millisecond
)

var errRequestTimeout = errors.New("ocr worker: request timed out")

// ClientOption configures a Client.
type ClientOption func(*Client)

// WithExecCmd overrides how the worker subprocess command is constructed.
// Intended for tests (e.g. TestHelperProcess).
func WithExecCmd(fn func() (*exec.Cmd, error)) ClientOption {
	return func(c *Client) { c.execCmd = fn }
}

// WithRequestTimeout sets the per-request timeout.
func WithRequestTimeout(d time.Duration) ClientOption {
	return func(c *Client) { c.reqTimeout = d }
}

// WithCloseTimeout sets how long Close waits after closing stdin before
// killing the worker subprocess.
func WithCloseTimeout(d time.Duration) ClientOption {
	return func(c *Client) { c.closeTimeout = d }
}

// WithRetryBackoff sets the delay before retrying after a freshly started
// worker crashes.
func WithRetryBackoff(d time.Duration) ClientOption {
	return func(c *Client) { c.retryBackoff = d }
}

// Client manages a single lazily spawned, short-lived OCR worker subprocess.
// Concurrent Recognize calls are serialized so they share the warm worker
// instead of spawning multiple Vision processes.
type Client struct {
	reqMu  sync.Mutex // serializes Recognize calls
	procMu sync.Mutex // guards proc
	proc   *workerProc

	execCmd      func() (*exec.Cmd, error)
	reqTimeout   time.Duration
	closeTimeout time.Duration
	retryBackoff time.Duration
}

// NewClient constructs a Client with the given options.
func NewClient(opts ...ClientOption) *Client {
	c := &Client{
		reqTimeout:   DefaultRequestTimeout,
		closeTimeout: DefaultCloseTimeout,
		retryBackoff: defaultRetryBackoff,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

var defaultClient = NewClient()

// CloseWorker gracefully stops the package-level OCR worker subprocess,
// closing its stdin and forcefully killing and reaping it if it does not exit
// within DefaultCloseTimeout.
func CloseWorker() { defaultClient.Close() }

func (c *Client) requestTimeout() time.Duration {
	if c.reqTimeout > 0 {
		return c.reqTimeout
	}
	return DefaultRequestTimeout
}

func (c *Client) closeWaitTimeout() time.Duration {
	if c.closeTimeout > 0 {
		return c.closeTimeout
	}
	return DefaultCloseTimeout
}

func (c *Client) retryDelay() time.Duration {
	if c.retryBackoff > 0 {
		return c.retryBackoff
	}
	return defaultRetryBackoff
}

// Recognize sends image and languages to the worker subprocess, lazily
// starting it on first use and retrying once if the worker exited or crashed.
func (c *Client) Recognize(image []byte, languages ...string) (Result, error) {
	if len(image) == 0 {
		return Result{}, errors.New("ocr: 图片为空")
	}
	if len(languages) == 0 {
		languages = DefaultLanguages
	}

	c.reqMu.Lock()
	defer c.reqMu.Unlock()

	var lastErr error
	for attempt := range 2 {
		p, reused, err := c.ensureWorker()
		if err != nil {
			return Result{}, fmt.Errorf("ocr worker: start: %w", err)
		}
		resp, err := c.call(p, image, languages)
		if err == nil {
			if resp.Unsupported {
				return Result{}, ErrUnsupported
			}
			if resp.Error != "" {
				return Result{}, errors.New(resp.Error)
			}
			return resp.Result, nil
		}
		lastErr = err
		if errors.Is(err, errRequestTimeout) {
			c.discardWorker(p, true)
			return Result{}, fmt.Errorf("ocr: 识别超时 (%s)", c.requestTimeout())
		}
		c.discardWorker(p, false)
		if p.closedByClient.Load() {
			return Result{}, fmt.Errorf("ocr worker: closed: %w", err)
		}
		if attempt == 0 && !reused {
			time.Sleep(c.retryDelay())
		}
	}
	return Result{}, fmt.Errorf("ocr worker: %w", lastErr)
}

// Close shuts down any running worker subprocess and reaps it cleanly.
func (c *Client) Close() {
	c.procMu.Lock()
	p := c.proc
	c.proc = nil
	c.procMu.Unlock()
	if p != nil {
		p.closedByClient.Store(true)
		p.shutdown(c.closeWaitTimeout(), false)
	}
}

func (c *Client) ensureWorker() (*workerProc, bool, error) {
	c.procMu.Lock()
	defer c.procMu.Unlock()

	if c.proc != nil {
		select {
		case <-c.proc.done:
			dead := c.proc
			c.proc = nil
			dead.closePipes()
		default:
			return c.proc, true, nil
		}
	}

	p, err := c.startWorker()
	if err != nil {
		return nil, false, err
	}
	c.proc = p
	return p, false, nil
}

func (c *Client) discardWorker(p *workerProc, forceKill bool) {
	c.procMu.Lock()
	if c.proc == p {
		c.proc = nil
	}
	c.procMu.Unlock()
	if p != nil {
		p.shutdown(c.closeWaitTimeout(), forceKill)
	}
}

func (c *Client) startWorker() (*workerProc, error) {
	var cmd *exec.Cmd
	var err error
	if c.execCmd != nil {
		cmd, err = c.execCmd()
	} else {
		var exe string
		exe, err = os.Executable()
		if err == nil {
			cmd = exec.Command(exe, "_ocr-worker")
		}
	}
	if err != nil {
		return nil, err
	}

	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		return nil, err
	}

	cmd.Stdin = inR
	cmd.Stdout = outW
	if cmd.Stderr == nil {
		cmd.Stderr = os.Stderr
	}

	if err := cmd.Start(); err != nil {
		_ = inR.Close()
		_ = inW.Close()
		_ = outR.Close()
		_ = outW.Close()
		return nil, err
	}
	// Close child ends in the parent so EOF propagates cleanly on exit and
	// cmd.Wait never touches parent-owned pipes.
	_ = inR.Close()
	_ = outW.Close()

	p := &workerProc{
		cmd:    cmd,
		stdin:  inW,
		stdout: outR,
		done:   make(chan struct{}),
	}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

func (c *Client) call(p *workerProc, image []byte, languages []string) (workerResponse, error) {
	type callResult struct {
		resp workerResponse
		err  error
	}
	ch := make(chan callResult, 1)
	go func() {
		if err := writeRequest(p.stdin, workerRequest{Languages: languages}, image); err != nil {
			ch <- callResult{err: err}
			return
		}
		resp, err := readResponse(p.stdout)
		if err != nil {
			ch <- callResult{err: err}
			return
		}
		ch <- callResult{resp: resp}
	}()

	timer := time.NewTimer(c.requestTimeout())
	defer timer.Stop()

	select {
	case r := <-ch:
		return r.resp, r.err
	case <-timer.C:
		// Kill and reap so the reader goroutine hits EOF and exits cleanly.
		p.shutdown(c.closeWaitTimeout(), true)
		<-ch
		return workerResponse{}, errRequestTimeout
	}
}

// workerProc tracks one running worker subprocess and its parent-side pipes.
type workerProc struct {
	cmd            *exec.Cmd
	stdin          *os.File
	stdout         *os.File
	done           chan struct{}
	waitErr        error
	closedByClient atomic.Bool
	closeOnce      sync.Once
	pipeOnce       sync.Once
}

func (p *workerProc) pid() int {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *workerProc) closeStdin() {
	p.closeOnce.Do(func() {
		_ = p.stdin.Close()
	})
}

func (p *workerProc) closePipes() {
	p.closeStdin()
	p.pipeOnce.Do(func() {
		_ = p.stdout.Close()
	})
}

// shutdown closes stdin to request clean exit, waits up to timeout (or kills
// immediately if forceKill is true), waits for cmd.Wait to reap the child, and
// closes the parent's stdout pipe.
func (p *workerProc) shutdown(timeout time.Duration, forceKill bool) {
	p.closeStdin()
	if forceKill {
		if p.cmd != nil && p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		<-p.done
		p.closePipes()
		return
	}
	select {
	case <-p.done:
	default:
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
			if p.cmd != nil && p.cmd.Process != nil {
				_ = p.cmd.Process.Kill()
			}
			<-p.done
		}
	}
	p.closePipes()
}
