// Package mcp exposes corpus to AI agents over the Model Context Protocol
// (streamable HTTP transport, bearer-token authenticated).
package mcp

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sajal/corpus/internal/timeline"
)

type setTimezoneInput struct {
	TZ            string `json:"tz" jsonschema:"IANA timezone name now in effect, e.g. Europe/Berlin"`
	EffectiveFrom string `json:"effective_from,omitempty" jsonschema:"RFC 3339 instant from which the timezone applies; defaults to now. Use a past instant to backfill a change that was logged late."`
}

type setTimezoneOutput struct {
	TZ            string `json:"tz"`
	EffectiveFrom string `json:"effective_from_utc"`
	LocalTime     string `json:"local_time_now"`
}

type localTimeOutput struct {
	LocalTime string `json:"local_time"`
	TZ        string `json:"tz"`
	UTCTime   string `json:"utc_time"`
}

// NewHandler returns the authenticated MCP endpoint. token must be non-empty;
// the MCP endpoint has no unauthenticated mode.
func NewHandler(tl *timeline.Timeline, token string) (http.Handler, error) {
	if token == "" {
		return nil, fmt.Errorf("mcp: bearer token must not be empty")
	}

	server := sdk.NewServer(&sdk.Implementation{Name: "corpus", Version: "0.1.0"}, nil)

	sdk.AddTool(server, &sdk.Tool{
		Name: "set_timezone",
		Description: "Record that the user's local timezone changed (e.g. they travelled). " +
			"Appends to the corpus/timezone timeline; all daily views and local-time answers follow it.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in setTimezoneInput) (*sdk.CallToolResult, setTimezoneOutput, error) {
		effective := time.Now()
		if in.EffectiveFrom != "" {
			t, err := time.Parse(time.RFC3339, in.EffectiveFrom)
			if err != nil {
				return nil, setTimezoneOutput{}, fmt.Errorf("effective_from: %w", err)
			}
			effective = t
		}
		if err := tl.Set(in.TZ, effective); err != nil {
			return nil, setTimezoneOutput{}, err
		}
		local, _, err := tl.Now()
		if err != nil {
			return nil, setTimezoneOutput{}, err
		}
		return nil, setTimezoneOutput{
			TZ:            in.TZ,
			EffectiveFrom: effective.UTC().Format(time.RFC3339),
			LocalTime:     local.Format(time.RFC3339),
		}, nil
	})

	sdk.AddTool(server, &sdk.Tool{
		Name: "get_local_time",
		Description: "Current local time for the user, per the corpus/timezone timeline. " +
			"Use this to anchor phrases like 'today' or 'this morning' before querying data.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in any) (*sdk.CallToolResult, localTimeOutput, error) {
		local, name, err := tl.Now()
		if err != nil {
			return nil, localTimeOutput{}, err
		}
		return nil, localTimeOutput{
			LocalTime: local.Format(time.RFC3339),
			TZ:        name,
			UTCTime:   local.UTC().Format(time.RFC3339),
		}, nil
	})

	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil)
	return requireBearer(token, handler), nil
}

func requireBearer(token string, next http.Handler) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
