package mcp

import (
	"context"
	"encoding/json"
)

// progressKey is the key of the progressReporter in the context of a call.
type progressKey struct{}

// progressReporter sends the progress of one call to a client that asked for
// it.
type progressReporter struct {
	c     *connection
	id    string
	call  *call
	token json.RawMessage
	// last is the progress sent last. The connection's mu guards it.
	last float64
}

// notification is a JSON-RPC notification.
type notification struct {
	Version string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type progressParams struct {
	Token    json.RawMessage `json:"progressToken"`
	Progress float64         `json:"progress"`
	Total    float64         `json:"total,omitempty"`
	Message  string          `json:"message,omitempty"`
}

// ReportProgress tells the client how far a tool call is: done of total, and
// a message for people. ctx is the one that Call got. It does nothing for a
// client that did not ask for progress, for a call that has ended, and unless
// done has grown since the last report, from 0.
func ReportProgress(ctx context.Context, done, total float64, message string) {
	r, ok := ctx.Value(progressKey{}).(*progressReporter)
	if !ok {
		return
	}
	r.c.mu.Lock()
	defer r.c.mu.Unlock()
	if done <= r.last || r.c.calls[r.id] != r.call {
		return
	}
	r.last = done
	r.c.send(nil, notification{Version: "2.0", Method: "notifications/progress", Params: progressParams{r.token, done, total, message}})
}

// withProgress returns ctx with a reporter for the call of m, if its client
// asks for progress with a token that can be one.
//
//declscope:shared // call.go gives it to the tools
func (c *connection) withProgress(ctx context.Context, m message, running *call) context.Context {
	meta, _ := decodeObject(m.params["_meta"])
	token := meta["progressToken"]
	if !isID(token) {
		return ctx
	}
	return context.WithValue(ctx, progressKey{}, &progressReporter{c: c, id: string(m.id), call: running, token: token})
}
