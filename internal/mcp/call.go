package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
)

// maxCalls limits the calls in progress. A client past it gets an error it
// can act on.
//
//declscope:shared(test) // server_test.go exceeds it
const maxCalls = 8

// call is a call in progress.
//
//declscope:shared // connection.go keeps them
type call struct {
	//declscope:private
	cancel context.CancelFunc
}

// callResult is the result of tools/call.
type callResult struct {
	statelessFields
	Content    []textContent   `json:"content"`
	Structured json.RawMessage `json:"structuredContent,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// startCall runs a tool in the background and answers the request when it
// returns.
//
//declscope:shared // connection.go dispatches tools/call to it
func (c *connection) startCall(m message, stateless bool) *wireError {
	name, ok := decodeString(m.params["name"])
	if !ok {
		return errorf(codeInvalidParams, "the name of the tool is missing or not a string")
	}
	i := slices.IndexFunc(c.srv.Tools, func(t Tool) bool { return t.Name == name })
	if i < 0 {
		return errorf(codeInvalidParams, "Unknown tool: %q", name)
	}
	args := m.params["arguments"]
	if isNull(args) {
		args = json.RawMessage("{}")
	}
	if _, ok := decodeObject(args); !ok {
		return errorf(codeInvalidParams, "the arguments are not an object")
	}
	ctx, cancel := context.WithCancel(c.ctx)
	running := &call{cancel: cancel}
	id := string(m.id)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.calls[id] != nil {
		cancel()
		return errorf(codeInvalidRequest, "a request with this id is in progress")
	}
	if len(c.calls) >= maxCalls {
		cancel()
		const refusal = "too many calls in progress: wait until one has finished"
		c.log.Warn("tool failed", "tool", name, "err", refusal)
		r := textResult(refusal)
		r.IsError = true
		c.answer(m, stateless, r)
		return nil
	}
	c.calls[id] = running
	c.running.Go(func() {
		defer cancel()
		result, err := c.srv.Tools[i].Call(c.withProgress(ctx, m, running), args)
		r := toolResult(result)
		if err != nil {
			r = textResult(err.Error())
			r.IsError = true
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.calls[id] != running {
			return // canceled: the client no longer expects an answer
		}
		delete(c.calls, id)
		if err != nil {
			c.log.Warn("tool failed", "tool", name, "err", err)
		}
		c.answer(m, stateless, r)
	})
	return nil
}

// answer sends the result of a call. The caller holds mu.
func (c *connection) answer(m message, stateless bool, r callResult) {
	if stateless {
		r.statelessFields = c.statelessFields()
	}
	c.write(m.id, r)
}

// cancelCall ends the call of a request, which then gets no answer. It
// ignores a request that is not in progress.
//
//declscope:shared // connection.go handles the notification
func (c *connection) cancelCall(id json.RawMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if running := c.calls[string(id)]; running != nil {
		delete(c.calls, string(id))
		running.cancel()
	}
}

func textResult(texts ...string) callResult {
	r := callResult{Content: []textContent{}}
	for _, t := range texts {
		r.Content = append(r.Content, textContent{Type: "text", Text: t})
	}
	return r
}

// toolResult gives the JSON as structured content, and once more as text for
// the clients that show text only, as the specification asks.
func toolResult(result Result) callResult {
	var text bytes.Buffer
	if err := json.Compact(&text, result.JSON); err != nil {
		text.Reset() // encodeLine reports it
	}
	r := textResult(slices.Concat([]string{text.String()}, result.Notes)...)
	r.Structured = result.JSON
	return r
}
