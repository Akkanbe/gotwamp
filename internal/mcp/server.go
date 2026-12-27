// Package mcp serves tools over the Model Context Protocol on a pair of
// streams (the stdio transport: one JSON-RPC 2.0 message per line). It has
// the part of the protocol that a server with tools and nothing else needs,
// and announces every tool as read-only unless it is marked as active.
//
// It serves clients of both kinds of revisions: those that open with
// initialize (2025-06-18 and 2025-11-25), and those that send the revision
// with each request (2026-07-28). The specification is at
// https://github.com/modelcontextprotocol/modelcontextprotocol.
package mcp

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
)

// Server is a set of tools and how it introduces itself.
type Server struct {
	// Name, Title and Version identify the server to the client.
	Name, Title, Version string
	// Instructions tell a model how to use the tools together.
	Instructions string
	// Tools are listed in this order.
	Tools []Tool
	// Log receives what goes wrong; nil discards it. It must not write to
	// the output of Serve.
	Log *slog.Logger
}

// Tool is something a model can call. It must not change anything unless it is
// Active: clients may run it without asking the user.
type Tool struct {
	// Name identifies the tool; Title is for people.
	Name, Title string
	// Description tells a model what the tool does and when to use it.
	Description string
	// InputSchema is the JSON Schema of the arguments, an object.
	InputSchema any
	// Active marks a tool that acts on something outside this server. It
	// must not destroy anything.
	Active bool
	// Call runs the tool with the arguments, a JSON object that has not been
	// checked against InputSchema. Its error goes to the model, which can
	// correct the call. It must return soon after ctx is done. One that
	// takes long can use ReportProgress.
	Call func(ctx context.Context, args json.RawMessage) (Result, error)
}

// Result is what a tool found.
type Result struct {
	// JSON is the result: a JSON object.
	JSON json.RawMessage
	// Notes tell the model what the result does not say by itself, such as
	// how to get the rest of it.
	Notes []string
}

// Serve answers the messages of in on out until in ends, and then returns
// nil once the calls in progress have finished or a short time has passed.
// It ends early with the error of ctx, or when in or out fails. A read from
// in that is still blocked then outlives it.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	log := s.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return serveConnection(ctx, s, log, in, out)
}
