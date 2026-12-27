package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// statelessRevision is the revision without a handshake: each request has it
// in its _meta.
const statelessRevision = "2026-07-28"

// handshakeRevisions open with initialize; the latest comes first. Those
// before 2025-06-18 are left out: they have no structured results, and one
// of them requires batches (ADR 0020).
var handshakeRevisions = []string{"2025-11-25", "2025-06-18"}

// The members of _meta that revision 2026-07-28 defines.
const (
	metaVersion      = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaServerInfo   = "io.modelcontextprotocol/serverInfo"
)

// drainTime is how long the calls in progress may go on after the end of the
// input, so that a script can pipe its requests in. It is also how long a
// message may wait, once the connection ends, for a client that does not read.
//
//declscope:shared(test) // server_test.go waits for it
const drainTime = 2 * time.Second

// listTTL is how long a client may keep the list of tools, which changes
// with the binary only.
const listTTL = time.Hour

// connection is one run of Serve.
//
//declscope:shared // call.go runs the tools of a connection
type connection struct {
	srv *Server
	log *slog.Logger
	// ctx is that of the calls in progress.
	ctx context.Context
	// cancel ends the connection.
	//
	//declscope:private
	cancel context.CancelCauseFunc
	// initialized is set by initialize. Only the loop of serveConnection
	// uses it.
	//
	//declscope:private
	initialized bool
	running     sync.WaitGroup
	// mu guards what follows, and the output.
	mu sync.Mutex
	//declscope:private
	out io.Writer
	// stuck is set once a message was given up: the output is still busy
	// with it.
	//
	//declscope:private
	stuck bool
	// calls are the calls in progress, by request id.
	calls map[string]*call
}

//declscope:shared // Serve is it
func serveConnection(ctx context.Context, srv *Server, log *slog.Logger, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancelCause(ctx)
	c := &connection{srv: srv, log: log, ctx: ctx, cancel: cancel, out: out, calls: map[string]*call{}}
	defer c.running.Wait()
	defer cancel(nil)

	type input struct {
		line []byte
		err  error
	}
	inputs := make(chan input)
	go func() {
		for r := newLineReader(in); ; {
			line, err := r.next()
			select {
			case inputs <- input{line, err}:
			case <-ctx.Done():
				return
			}
			if err != nil && !errors.Is(err, errLineTooLong) {
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case i := <-inputs:
			switch {
			case i.err == nil:
				c.receive(i.line)
			case errors.Is(i.err, errLineTooLong):
				log.Warn("message refused", "err", i.err)
				c.fail(nil, errorf(codeInvalidRequest, "the message is longer than %d octets", maxLine))
			case errors.Is(i.err, io.EOF):
				return c.drain()
			default:
				return fmt.Errorf("read the client's messages: %w", i.err)
			}
		}
	}
}

// drain waits for the calls in progress, but not for long.
func (c *connection) drain() error {
	idle := make(chan struct{})
	go func() {
		c.running.Wait()
		close(idle)
	}()
	select {
	case <-idle:
	case <-time.After(drainTime):
	case <-c.ctx.Done():
	}
	return context.Cause(c.ctx) // nil, but for a failed output or a canceled Serve
}

// receive handles one line of the input.
func (c *connection) receive(line []byte) {
	m, err := decodeMessage(line)
	switch {
	case err != nil:
		c.log.Warn("message refused", "err", err.Message)
		if m.id != nil || m.method == "" {
			c.fail(m.id, err)
		}
	case m.method == "":
		// A response, though this server asks nothing.
	case m.id == nil:
		if m.method == "notifications/cancelled" {
			c.cancelCall(m.params["requestId"])
		}
		// Any other notification needs nothing done, initialized included.
	default:
		if err := c.request(m); err != nil {
			c.log.Warn("request refused", "method", m.method, "err", err.Message)
			c.fail(m.id, err)
		}
	}
}

// request answers a request, or starts the call that will.
func (c *connection) request(m message) *wireError {
	if m.method == "initialize" {
		return c.initialize(m)
	}
	stateless, err := revisionOf(m)
	if err != nil {
		return err
	}
	switch {
	case m.method == "server/discover" && stateless:
		c.reply(m.id, discoverResult{
			statelessFields: c.cacheableFields(),
			Versions:        []string{statelessRevision}, Capabilities: serverCapabilities, Instructions: c.srv.Instructions,
		})
		return nil
	case m.method == "ping" && !stateless:
		c.reply(m.id, struct{}{})
		return nil
	case m.method != "tools/list" && m.method != "tools/call":
		return errorf(codeMethodNotFound, "method %q is not available: this server has tools only", m.method)
	case !stateless && !c.initialized:
		return errorf(codeInvalidParams, "the request has no %q in _meta, and no initialize came before it", metaVersion)
	case m.method == "tools/call":
		return c.startCall(m, stateless)
	}
	if !isNull(m.params["cursor"]) {
		return errorf(codeInvalidParams, "unknown cursor: the list of tools has one page")
	}
	list := listResult{Tools: c.toolList()}
	if stateless {
		list.statelessFields = c.cacheableFields()
	}
	c.reply(m.id, list)
	return nil
}

// revisionOf reports whether a request is one of revision 2026-07-28, which
// says so itself.
func revisionOf(m message) (stateless bool, err *wireError) {
	if isNull(m.params["_meta"]) {
		return false, nil
	}
	meta, ok := decodeObject(m.params["_meta"])
	if !ok {
		return false, errorf(codeInvalidParams, "_meta is not an object")
	}
	raw, ok := meta[metaVersion]
	if !ok {
		return false, nil
	}
	version, ok := decodeString(raw)
	if !ok {
		return false, errorf(codeInvalidParams, "%q in _meta is not a string", metaVersion)
	}
	if version != statelessRevision {
		err := errorf(codeUnsupportedVersion, "Unsupported protocol version")
		err.Data = map[string]any{"supported": []string{statelessRevision}, "requested": version}
		return false, err
	}
	if _, ok := decodeObject(meta[metaCapabilities]); !ok {
		return false, errorf(codeInvalidParams, "%q in _meta is missing or not an object", metaCapabilities)
	}
	return true, nil
}

// initialize agrees on a revision with a client that opens with a handshake.
func (c *connection) initialize(m message) *wireError {
	version, ok := decodeString(m.params["protocolVersion"])
	if !ok {
		return errorf(codeInvalidParams, "protocolVersion is missing or not a string")
	}
	if !slices.Contains(handshakeRevisions, version) {
		version = handshakeRevisions[0] // the client leaves if it cannot do with it
	}
	c.initialized = true
	c.reply(m.id, initializeResult{
		Version: version, Capabilities: serverCapabilities, ServerInfo: c.srv.info(), Instructions: c.srv.Instructions,
	})
	return nil
}

// serverCapabilities say that there are tools, and that their list does not
// change.
var serverCapabilities = map[string]any{"tools": struct{}{}}

type implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

func (s *Server) info() implementation {
	return implementation{Name: s.Name, Title: s.Title, Version: s.Version}
}

type initializeResult struct {
	Version      string         `json:"protocolVersion"`
	Capabilities map[string]any `json:"capabilities"`
	ServerInfo   implementation `json:"serverInfo"`
	Instructions string         `json:"instructions,omitempty"`
}

type discoverResult struct {
	statelessFields
	Versions     []string       `json:"supportedVersions"`
	Capabilities map[string]any `json:"capabilities"`
	Instructions string         `json:"instructions,omitempty"`
}

type listResult struct {
	statelessFields
	Tools []toolInfo `json:"tools"`
}

type toolInfo struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema any            `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

// toolList describes the tools. One that is not active changes nothing, and
// reaches nothing but what this server stands for. An active one destroys
// nothing, but reaches further, and does it once more when called again.
func (c *connection) toolList() []toolInfo {
	list := make([]toolInfo, 0, len(c.srv.Tools))
	for _, t := range c.srv.Tools {
		hints := map[string]any{"readOnlyHint": true, "openWorldHint": false}
		if t.Active {
			hints = map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": true}
		}
		list = append(list, toolInfo{Name: t.Name, Title: t.Title, Description: t.Description, InputSchema: t.InputSchema, Annotations: hints})
	}
	return list
}

// statelessFields are what revision 2026-07-28 adds to a result. The others
// go without.
//
//declscope:shared // call.go answers in both kinds of revisions
type statelessFields struct {
	ResultType string         `json:"resultType,omitempty"`
	Meta       map[string]any `json:"_meta,omitempty"`
	// TTL is a pointer because the field is required where it belongs.
	//
	//declscope:private
	TTL *int64 `json:"ttlMs,omitempty"`
	//declscope:private
	CacheScope string `json:"cacheScope,omitempty"`
}

//declscope:shared // call.go answers in both kinds of revisions
func (c *connection) statelessFields() statelessFields {
	return statelessFields{ResultType: "complete", Meta: map[string]any{metaServerInfo: c.srv.info()}}
}

// cacheableFields are those of a result that is the same for every client.
func (c *connection) cacheableFields() statelessFields {
	f := c.statelessFields()
	ttl := listTTL.Milliseconds()
	f.TTL, f.CacheScope = &ttl, "public"
	return f
}

// response is a JSON-RPC response. MCP leaves the id of an error out when
// the request had none that could be read.
type response struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *wireError      `json:"error,omitempty"`
}

func (c *connection) reply(id json.RawMessage, result any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.write(id, result)
}

func (c *connection) fail(id json.RawMessage, err *wireError) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.send(id, response{Version: "2.0", ID: id, Error: err})
}

// write sends a result. The caller holds mu.
//
//declscope:shared // call.go answers a call under the lock that ends it
func (c *connection) write(id json.RawMessage, result any) {
	c.send(id, response{Version: "2.0", ID: id, Result: result})
}

// send writes one line, a message that answers the request id if that is not
// nil. An output that fails ends the connection. The caller holds mu.
//
//declscope:shared // progress.go sends notifications
func (c *connection) send(id json.RawMessage, message any) {
	b, err := encodeLine(message)
	if err != nil {
		c.log.Error("cannot encode a result", "err", err)
		b, _ = encodeLine(response{Version: "2.0", ID: id, Error: errorf(codeInternal, "cannot encode the result: %v", err)})
	}
	if err := c.writeLine(b); err != nil {
		c.cancel(fmt.Errorf("write to the client: %w", err))
	}
}

// writeLine writes b to the output. A client that does not read blocks it, but
// not past the end of the connection, or Serve would never return. The caller
// holds mu.
func (c *connection) writeLine(b []byte) error {
	if c.stuck {
		return nil
	}
	written := make(chan error, 1)
	go func() {
		_, err := c.out.Write(b)
		written <- err
	}()
	select {
	case err := <-written:
		return err
	case <-c.ctx.Done():
	}
	select {
	case err := <-written:
		return err
	case <-time.After(drainTime):
		c.stuck = true
		return nil
	}
}

func encodeLine(message any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(message)
	return b.Bytes(), err
}
