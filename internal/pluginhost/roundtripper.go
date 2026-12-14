package pluginhost

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"sync"
)

type streamHead struct {
	status  int
	headers map[string]string
	err     error
}

type streamCall struct {
	id      int64
	headCh  chan streamHead
	pw      *io.PipeWriter
	cancel  func()
	once    sync.Once
	gotHead bool
}

func (s *streamCall) handleFrame(frame rpcFrame, decode func(string) ([]byte, error)) {
	switch frame.Event {
	case "head":
		s.gotHead = true
		select {
		case s.headCh <- streamHead{status: frame.Status, headers: frame.Headers}:
		default:
		}
	case "chunk":
		data, err := decode(frame.Data)
		if err != nil {
			s.fail(err)
			return
		}
		if len(data) > 0 {
			if _, wErr := s.pw.Write(data); wErr != nil {
				s.cancel()
			}
		}
	default:
		if frame.Error != nil {
			s.fail(errors.New(frame.Error.Message))
			return
		}
		s.finish()
	}
}

func (s *streamCall) fail(err error) {
	s.once.Do(func() {
		if !s.gotHead {
			select {
			case s.headCh <- streamHead{err: err}:
			default:
			}
		}
		_ = s.pw.CloseWithError(err)
	})
}

func (s *streamCall) finish() {
	s.once.Do(func() {
		if !s.gotHead {
			select {
			case s.headCh <- streamHead{status: http.StatusOK, headers: map[string]string{}}:
			default:
			}
		}
		_ = s.pw.Close()
	})
}

type abortOnCloseBody struct {
	io.ReadCloser
	onClose func()
}

func (b *abortOnCloseBody) Close() error {
	b.onClose()
	return b.ReadCloser.Close()
}

// FetchRoundTrip streams an HTTP request through a plugin's custom loader.fetch inside the JS host.
func (h *Host) FetchRoundTrip(ctx context.Context, params FetchParams) (*http.Response, error) {
	if err := h.ensureReady(ctx); err != nil {
		return nil, err
	}

	id := h.nextID.Add(1)
	pr, pw := io.Pipe()
	sc := &streamCall{
		id:     id,
		headCh: make(chan streamHead, 1),
		pw:     pw,
		cancel: func() {
			_ = h.writeRPC(map[string]any{"method": "abort", "params": map[string]any{"id": id}})
		},
	}

	h.mu.Lock()
	h.streams[id] = sc
	h.mu.Unlock()

	cleanup := func() {
		sc.cancel()
		h.mu.Lock()
		delete(h.streams, id)
		h.mu.Unlock()
	}

	if err := h.writeRPC(map[string]any{
		"id":     id,
		"method": "fetch",
		"params": map[string]any{
			"provider":   params.Provider,
			"accountKey": params.AccountKey,
			"auth":       params.Auth,
			"proxy":      params.Proxy,
			"method":     params.Method,
			"url":        params.URL,
			"headers":    params.Headers,
			"bodyBase64": base64.StdEncoding.EncodeToString(params.Body),
		},
	}); err != nil {
		cleanup()
		_ = pr.Close()
		return nil, err
	}

	var head streamHead
	select {
	case <-ctx.Done():
		cleanup()
		_ = pr.Close()
		return nil, ctx.Err()
	case head = <-sc.headCh:
	}

	if head.err != nil {
		cleanup()
		_ = pr.Close()
		return nil, head.err
	}

	hdr := make(http.Header, len(head.headers))
	for k, v := range head.headers {
		hdr.Set(k, v)
	}
	return &http.Response{
		StatusCode: head.status,
		Status:     http.StatusText(head.status),
		Header:     hdr,
		Body: &abortOnCloseBody{
			ReadCloser: pr,
			onClose:    cleanup,
		},
	}, nil
}
