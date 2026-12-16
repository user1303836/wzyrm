package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestMCPRejectsInvalidToolArgumentsBeforeRequest(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Errorf("invalid arguments reached %s %s", req.Method, req.URL)
		return cliResponse(200, "{}")
	})
	for _, raw := range []string{
		`{"name":"search_items","arguments":{}}`,
		`{"name":"get_channel_items","arguments":{"channel":42}}`,
		`{"name":"get_channel_items","arguments":{"limit":1.5}}`,
		`{"name":"post_item","arguments":{"channel":"notes","body":"hello","thread_id":9}}`,
		`{"name":"post_item","arguments":{"channel":"notes","body":"hello","ref_item_ids":"item"}}`,
		`{"name":"tag_item","arguments":{"item_id":"one","remove":["first",false]}}`,
	} {
		got, rpcErr := handleMCPMethod(t.Context(), client, "tools/call", json.RawMessage(raw))
		res, _ := got.(map[string]any)
		if rpcErr != nil || res["isError"] != true {
			t.Errorf("expected argument error for %s: %v, %v", raw, got, rpcErr)
		}
	}
}

func TestMCPEnvelopeAndExactIDs(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	calls := 0
	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"saved"}`))}, nil
	})
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":9007199254740993,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":"a-2","method":"tools/call","params":{"name":"post_item","arguments":{"channel":"general","body":"ok"}}}`,
		`{"jsonrpc":"1.0","id":3,"method":"tools/call","params":{"name":"post_item","arguments":{"channel":"general","body":"wrong version"}}}`,
		`{"jsonrpc":"2.0","id":{},"method":"tools/call","params":{"name":"post_item","arguments":{"channel":"general","body":"invalid id"}}}`,
		`{"jsonrpc":"2.0","id":4}`,
		`{"jsonrpc":"2.0","id":5,"method":true}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
	}, "\n")
	var out bytes.Buffer
	if err := runMCPServerRW(t.Context(), client, strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("made %d writes for one valid tool request", calls)
	}
	type response struct {
		ID     json.RawMessage    `json:"id"`
		Result json.RawMessage    `json:"result"`
		Error  struct{ Code int } `json:"error"`
	}
	var responses []response
	for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
		responses = append(responses, response{})
		if err := json.Unmarshal(line, &responses[len(responses)-1]); err != nil {
			t.Fatal(err)
		}
	}
	if len(responses) != 6 || string(responses[0].ID) != "9007199254740993" ||
		string(responses[1].ID) != `"a-2"` || !bytes.Contains(responses[1].Result, []byte("saved")) {
		t.Errorf("invalid MCP responses:\n%s", out.String())
	}
	for _, resp := range responses[2:] {
		if resp.Error.Code != -32600 {
			t.Errorf("malformed request got %+v", resp)
		}
	}
}

func TestMCPStopsWhenOutputCloses(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	reader.Close()
	for _, line := range []string{`{bad json`, `{"jsonrpc":"2.0","id":2,"method":"ping"}`} {
		if err := runMCPServerRW(t.Context(), nil, strings.NewReader(line), writer); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("got %v for %q, want a closed pipe", err, line)
		}
	}
}
