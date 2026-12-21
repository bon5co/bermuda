package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// RPCCall is one JSON-RPC request.
type RPCCall struct {
	Method string
	Params any
}

type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    *struct {
			Kind string `json:"kind"`
			Hint string `json:"hint"`
		} `json:"data"`
	} `json:"error"`
}

// RPC sends one JSON-RPC 2.0 request through "hc connect" and decodes the
// result into out (nil to discard it).
//
// hc connect speaks one request per line on stdin and answers one response per
// line on stdout. The process is started per call and stdin is closed after the
// request, which is how it learns to answer and exit: slower than a held
// connection by one process start, and with no connection to lose track of.
func (h *HC) RPC(ctx context.Context, method string, params, out any) error {
	results, err := h.RPCMulti(ctx, []RPCCall{{Method: method, Params: params}})
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(results[0], out); err != nil {
		return fmt.Errorf("hc connect %s: decode result: %w", method, err)
	}
	return nil
}

// RPCMulti sends several requests in one hc connect process and returns their
// results in order. The first request answered with an error fails the whole
// call, and the error is a *CallError carrying the error JSON's kind.
func (h *HC) RPCMulti(ctx context.Context, calls []RPCCall) ([]json.RawMessage, error) {
	if len(calls) == 0 {
		return nil, nil
	}
	var in strings.Builder
	for i, c := range calls {
		params := []byte("{}")
		if c.Params != nil {
			var err error
			if params, err = json.Marshal(c.Params); err != nil {
				return nil, fmt.Errorf("hc connect %s: encode params: %w", c.Method, err)
			}
		}
		method, _ := json.Marshal(c.Method)
		// Key order is fixed (jsonrpc, id, method, params): the id comes before
		// anything a caller controls, so a fake that has to find it in a line
		// can do so without parsing JSON.
		fmt.Fprintf(&in, `{"jsonrpc":"2.0","id":%d,"method":%s,"params":%s}`+"\n", i+1, method, params)
	}
	stdout, runErr := run(ctx, h.Bin, in.String(), h.callTimeout(), "connect")

	byID := map[int]rpcResponse{}
	for _, line := range bytes.Split(stdout, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var resp rpcResponse
		if json.Unmarshal(line, &resp) != nil {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSpace(string(resp.ID)))
		if err != nil {
			continue // a notification, or the parse error for a line we did not write
		}
		byID[id] = resp
	}

	results := make([]json.RawMessage, len(calls))
	for i, c := range calls {
		resp, ok := byID[i+1]
		desc := "hc connect " + c.Method
		if !ok {
			if runErr != nil {
				return nil, runErr
			}
			return nil, &CallError{Cmd: desc, Kind: "no_reply", Message: "hc connect closed without answering"}
		}
		if resp.Error != nil {
			ce := &CallError{Cmd: desc, Message: resp.Error.Message}
			if resp.Error.Data != nil {
				ce.Kind = resp.Error.Data.Kind
			}
			if ce.Kind == "" {
				ce.Kind = "rpc_" + strconv.Itoa(resp.Error.Code)
			}
			return nil, ce
		}
		results[i] = resp.Result
	}
	return results, nil
}
