package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type UpstreamEvent map[string]any

func StreamUpstream(ctx context.Context, urlStr, apiKey string, models []string, messages []Message, temperature float64, task string, onEvent func(UpstreamEvent) error, onRetry func() error, logf func(map[string]any)) error {
	var lastErr error
	started := false
	seen := map[string]bool{}
	ordered := []string{}
	for _,m := range models { m=strings.TrimSpace(m); if m==""||seen[m]{continue}; seen[m]=true; ordered=append(ordered,m) }
	for i, model := range ordered {
		if i>0 { if onRetry!=nil { _ = onRetry() } }
		startup := []time.Duration{25*time.Second,35*time.Second,45*time.Second}
		st := startup[0]; if i < len(startup) { st = startup[i] }
		err := streamOnce(ctx, urlStr, apiKey, model, messages, temperature, task, onEvent, st, 120*time.Second, logf, &started)
		if err == nil { return nil }
		lastErr = err
		var ue *UpErr
		if errors.As(err,&ue) { if started || !ue.Retryable { return err } ; continue }
		if started { return err }
	}
	if lastErr==nil { lastErr = &UpErr{Code:"upstream_unconfigured"} }
	return lastErr
}

type UpErr struct { Code string; Status int; Retryable bool }
func (e *UpErr) Error() string { return e.Code }

func streamOnce(ctx context.Context, urlStr, apiKey, model string, messages []Message, temperature float64, task string, onEvent func(UpstreamEvent) error, startup, idle time.Duration, logf func(map[string]any), started *bool) error {
	bodyObj := map[string]any{"model":model,"messages":messages,"stream":true,"temperature":temperature}
	b,_ := json.Marshal(bodyObj)
	req, err := http.NewRequestWithContext(ctx, "POST", urlStr, bytes.NewReader(b))
	if err != nil { return &UpErr{Code:"upstream_connection"} }
	req.Header.Set("Content-Type","application/json")
	req.Header.Set("Accept","text/event-stream")
	req.Header.Set("Authorization","Bearer "+apiKey)
	req.Header.Set("X-FreeLLM-Task-Type", task)

	client := &http.Client{Timeout:0}
	startedAt := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err()!=nil { return &UpErr{Code:"client_closed", Retryable:false} }
		return &UpErr{Code:"upstream_connection", Retryable:true}
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	route := resp.Header.Get("x-routed-via")
	if status < 200 || status >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		quota := status==429 || status==402 || status==403 || status==404
		code := "upstream_http"; if quota { code = "quota_exhausted" }
		if logf!=nil { logf(map[string]any{"model":model,"route":route,"status":status,"firstTextMs":nil,"elapsedMs":time.Since(startedAt).Milliseconds(),"result":code}) }
		return &UpErr{Code:code, Status:status, Retryable:quota}
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "text/event-stream") || resp.Body==nil {
		return &UpErr{Code:"invalid_stream"}
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte,0,64*1024), 1024*1024)
	// We'll parse SSE frames manually by lines.
	reader := bufio.NewReader(resp.Body)
	_ = scanner
	var firstTextMs interface{} = nil
	finished := false
	gotText := false
	deadline := time.Now().Add(startup)
	for {
		if time.Now().After(deadline) {
			code := "stream_idle_timeout"; if !gotText { code = "first_token_timeout" }
			if logf!=nil { logf(map[string]any{"model":model,"route":route,"status":status,"firstTextMs":firstTextMs,"elapsedMs":time.Since(startedAt).Milliseconds(),"result":code}) }
			return &UpErr{Code:code}
		}
		// read with timeout by using a goroutine? Simplify: set read deadline via transport not possible here; rely on idle timer via context.
		// Instead use a channel read.
		lineCh := make(chan struct{ line string; err error },1)
		go func(){ l, err := readSSEFrame(reader); lineCh <- struct{ line string; err error }{l,err} }()
		select {
		case <-ctx.Done():
			return &UpErr{Code:"client_closed"}
		case r := <-lineCh:
			if r.err != nil {
				if r.err == io.EOF { break }
				if ctx.Err()!=nil { return &UpErr{Code:"client_closed"} }
				if logf!=nil { logf(map[string]any{"model":model,"route":route,"status":status,"firstTextMs":firstTextMs,"elapsedMs":time.Since(startedAt).Milliseconds(),"result":"upstream_connection"}) }
				return &UpErr{Code:"upstream_connection"}
			}
			data := r.line
			if data == "" { continue }
			if data == "[DONE]" { finished=true; goto done }
			var ev UpstreamEvent
			if err := json.Unmarshal([]byte(data), &ev); err != nil { return &UpErr{Code:"invalid_stream"} }
			if ev["error"] != nil { return &UpErr{Code:"upstream_event"} }
			// extract delta
			if choices, ok := ev["choices"].([]any); ok && len(choices)>0 {
				if ch,ok := choices[0].(map[string]any); ok {
					if delta,ok := ch["delta"].(map[string]any); ok {
						if txt,ok := delta["content"].(string); ok && txt!="" {
							if !gotText { gotText=true; *started=true; ms := time.Since(startedAt).Milliseconds(); firstTextMs=ms }
							deadline = time.Now().Add(idle)
						}
					}
					if fr,ok := ch["finish_reason"]; ok && fr!=nil && fmt.Sprint(fr)!="" && fmt.Sprint(fr)!="<nil>" { finished=true }
				}
			}
			if route=="" { if m,ok := ev["model"].(string); ok { route=m } }
			if err := onEvent(ev); err != nil { return err }
			if finished { goto done }
		}
	}
done:
	if !gotText { if logf!=nil { logf(map[string]any{"model":model,"route":route,"status":status,"firstTextMs":firstTextMs,"elapsedMs":time.Since(startedAt).Milliseconds(),"result":"empty_stream"}) }; return &UpErr{Code:"empty_stream"} }
	if !finished { if logf!=nil { logf(map[string]any{"model":model,"route":route,"status":status,"firstTextMs":firstTextMs,"elapsedMs":time.Since(startedAt).Milliseconds(),"result":"truncated_stream"}) }; return &UpErr{Code:"truncated_stream"} }
	if logf!=nil { logf(map[string]any{"model":model,"route":route,"status":status,"firstTextMs":firstTextMs,"elapsedMs":time.Since(startedAt).Milliseconds(),"result":"ok"}) }
	return nil
}

// readSSEFrame reads until blank line and returns joined data: lines.
func readSSEFrame(r *bufio.Reader) (string, error) {
	data := []string{}
	for {
		line, err := r.ReadString('\n')
		if err != nil && line=="" { return "", err }
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if len(data)>0 { return strings.Join(data,"\n"), nil }
			if err!=nil { return "", err }
			continue
		}
		if strings.HasPrefix(line, "data:") {
			d := strings.TrimPrefix(line, "data:")
			d = strings.TrimPrefix(d, " ")
			data = append(data, d)
		}
		// ignore other fields
		if err == io.EOF { if len(data)>0 { return strings.Join(data,"\n"), nil }; return "", io.EOF }
	}
}
