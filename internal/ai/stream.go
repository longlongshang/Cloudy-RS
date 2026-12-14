package ai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

var errIdle = errors.New("stream idle timeout")
var errIncomplete = errors.New("incomplete model stream")

type idleReader struct {
	body    io.Reader
	timeout time.Duration
	cancel  context.CancelCauseFunc
}

func (r idleReader) Read(p []byte) (int, error) {
	// Bound each wait for bytes, including waits inside a partial SSE event.
	// Join a fired timer so it cannot cancel a later read.
	fired := make(chan struct{})
	timer := time.AfterFunc(r.timeout, func() {
		r.cancel(errIdle)
		close(fired)
	})
	n, err := r.body.Read(p)
	if !timer.Stop() {
		<-fired
	}
	return n, err
}

type eventStream struct {
	ctx    context.Context
	body   io.Reader
	vendor string
	status int
}

func (s eventStream) read(handle func(kind string, data []byte) (bool, error)) error {
	scanner := bufio.NewScanner(s.body)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	var kind string
	var data []byte
	dispatch := func() (bool, error) {
		if len(data) == 0 {
			return false, nil
		}
		if err := s.ctx.Err(); err != nil {
			return false, err
		}
		var envelope struct {
			Error json.RawMessage
		}
		if kind == "error" || (json.Unmarshal(data, &envelope) == nil &&
			len(envelope.Error) > 0 && string(envelope.Error) != "null") {
			return false, providerError(s.vendor, s.status, data)
		}
		return handle(kind, data)
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			done, err := dispatch()
			if done || err != nil {
				return err
			}
			kind, data = "", data[:0]
			continue
		}
		field, value, _ := strings.Cut(string(line), ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			kind = value
		case "data":
			if len(data) != 0 {
				data = append(data, '\n')
			}
			data = append(data, value...)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	_, err := dispatch()
	return err
}
