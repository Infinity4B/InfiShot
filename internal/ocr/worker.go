package ocr

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// DefaultIdleTimeout is how long the OCR worker stays warm waiting for the
// next request before exiting cleanly to release Vision's model memory.
const DefaultIdleTimeout = 28 * time.Second

const (
	maxHeaderBytes   = 1 << 20  // 1 MiB
	maxImageBytes    = 64 << 20 // 64 MiB
	maxResponseBytes = 16 << 20 // 16 MiB
)

type workerRequest struct {
	Languages []string `json:"languages,omitempty"`
}

type workerResponse struct {
	Result      Result `json:"result"`
	Error       string `json:"error,omitempty"`
	Unsupported bool   `json:"unsupported,omitempty"`
}

// writeRequest encodes one request frame onto w:
//
//	uint32(headerLen) | JSON(header) | uint32(imageLen) | raw image bytes
func writeRequest(w io.Writer, req workerRequest, img []byte) error {
	if len(img) > maxImageBytes {
		return fmt.Errorf("ocr worker: image too large (%d bytes)", len(img))
	}
	hdr, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("ocr worker: marshal request: %w", err)
	}
	if len(hdr) > maxHeaderBytes {
		return fmt.Errorf("ocr worker: header too large (%d bytes)", len(hdr))
	}
	prefix := make([]byte, 4+len(hdr)+4)
	binary.BigEndian.PutUint32(prefix[0:4], uint32(len(hdr)))
	copy(prefix[4:4+len(hdr)], hdr)
	binary.BigEndian.PutUint32(prefix[4+len(hdr):], uint32(len(img)))
	if err := writeFull(w, prefix); err != nil {
		return err
	}
	if len(img) > 0 {
		if err := writeFull(w, img); err != nil {
			return err
		}
	}
	return nil
}

// readRequest decodes one request frame from r. It returns io.EOF if r reaches
// EOF cleanly at a frame boundary.
func readRequest(r io.Reader) (workerRequest, []byte, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return workerRequest{}, nil, io.EOF
		}
		return workerRequest{}, nil, fmt.Errorf("ocr worker: read header length: %w", err)
	}
	headerLen := binary.BigEndian.Uint32(lenBuf[:])
	if headerLen == 0 || headerLen > maxHeaderBytes {
		return workerRequest{}, nil, fmt.Errorf("ocr worker: invalid header length %d", headerLen)
	}
	hdr := make([]byte, headerLen)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return workerRequest{}, nil, fmt.Errorf("ocr worker: read header: %w", err)
	}
	var req workerRequest
	if err := json.Unmarshal(hdr, &req); err != nil {
		return workerRequest{}, nil, fmt.Errorf("ocr worker: decode header: %w", err)
	}
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return workerRequest{}, nil, fmt.Errorf("ocr worker: read image length: %w", err)
	}
	imageLen := binary.BigEndian.Uint32(lenBuf[:])
	if imageLen > maxImageBytes {
		return workerRequest{}, nil, fmt.Errorf("ocr worker: invalid image length %d", imageLen)
	}
	var img []byte
	if imageLen > 0 {
		img = make([]byte, imageLen)
		if _, err := io.ReadFull(r, img); err != nil {
			return workerRequest{}, nil, fmt.Errorf("ocr worker: read image: %w", err)
		}
	}
	return req, img, nil
}

// writeResponse encodes one response frame onto w:
//
//	uint32(respLen) | JSON(response)
func writeResponse(w io.Writer, resp workerResponse) error {
	body, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("ocr worker: marshal response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("ocr worker: response too large (%d bytes)", len(body))
	}
	frame := make([]byte, 4+len(body))
	binary.BigEndian.PutUint32(frame[0:4], uint32(len(body)))
	copy(frame[4:], body)
	return writeFull(w, frame)
}

// readResponse decodes one response frame from r.
func readResponse(r io.Reader) (workerResponse, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return workerResponse{}, fmt.Errorf("ocr worker: read response length: %w", err)
	}
	respLen := binary.BigEndian.Uint32(lenBuf[:])
	if respLen == 0 || respLen > maxResponseBytes {
		return workerResponse{}, fmt.Errorf("ocr worker: invalid response length %d", respLen)
	}
	body := make([]byte, respLen)
	if _, err := io.ReadFull(r, body); err != nil {
		return workerResponse{}, fmt.Errorf("ocr worker: read response: %w", err)
	}
	var resp workerResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return workerResponse{}, fmt.Errorf("ocr worker: decode response: %w", err)
	}
	return resp, nil
}

func writeFull(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// RunWorker serves framed OCR requests from in and writes framed responses to
// out until stdin reaches EOF (including parent exit / SIGKILL) or no new
// request arrives within idleTimeout. Both clean EOF and idle timeout return
// nil so the worker exits with code 0.
func RunWorker(in io.Reader, out io.Writer, idleTimeout time.Duration) error {
	return runWorker(in, out, idleTimeout, recognizeDirect)
}

type readFrameResult struct {
	req   workerRequest
	image []byte
	err   error
}

func runWorker(in io.Reader, out io.Writer, idleTimeout time.Duration, recognizeFn func([]byte, []string) (Result, error)) error {
	reqCh := make(chan readFrameResult)
	go func() {
		for {
			req, img, err := readRequest(in)
			reqCh <- readFrameResult{req: req, image: img, err: err}
			if err != nil {
				return
			}
		}
	}()

	var timer *time.Timer
	var timerC <-chan time.Time
	if idleTimeout > 0 {
		timer = time.NewTimer(idleTimeout)
		defer timer.Stop()
		timerC = timer.C
	}

	for {
		select {
		case r := <-reqCh:
			if timer != nil {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			}
			if errors.Is(r.err, io.EOF) {
				return nil
			}
			if r.err != nil {
				return r.err
			}

			var resp workerResponse
			if len(r.image) == 0 {
				resp.Error = "ocr: 图片为空"
			} else {
				langs := r.req.Languages
				if len(langs) == 0 {
					langs = DefaultLanguages
				}
				res, err := recognizeFn(r.image, langs)
				if err != nil {
					resp.Error = err.Error()
					resp.Unsupported = errors.Is(err, ErrUnsupported)
				} else {
					resp.Result = res
				}
			}

			if err := writeResponse(out, resp); err != nil {
				return err
			}
			if timer != nil {
				timer.Reset(idleTimeout)
			}

		case <-timerC:
			return nil
		}
	}
}
