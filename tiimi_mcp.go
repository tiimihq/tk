package main

import (
	"context"
	"fmt"
	"os"

	"github.com/tiimihq/tk/internal/mcp"
)

// tk tiimi mcp <dir>
//
// Serves the Tiimi work service to an AI tool over the Model Context Protocol on standard input and output.
// It acts as the agent whose credential is in TIIMI_CREDENTIAL, never as a person, and exposes only what that
// credential may do. Standard output carries protocol messages only; diagnostics go to standard error.
func cmdTiimiMCP(ctx context.Context, rest []string) error {
	if len(rest) != 1 {
		return fmt.Errorf("usage: tk tiimi mcp <dir>   (an MCP server for one agent; set TIIMI_CREDENTIAL to that agent's credential)")
	}
	backend, err := mcp.Connect(ctx, rest[0], os.Getenv("TIIMI_CREDENTIAL"))
	if err != nil {
		return err
	}
	srv := &mcp.Server{Backend: backend, Name: "tiimi", Version: version, Log: os.Stderr}
	return srv.Serve(ctx, os.Stdin, os.Stdout)
}
