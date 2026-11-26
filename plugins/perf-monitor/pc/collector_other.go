//go:build !windows

package pc

import (
	"context"
	"encoding/json"
	"errors"

	"sidecenter/pkg/plugin"
)

type perfPlugin struct{}

func init() {
	plugin.RegisterPC(&perfPlugin{})
}

func (p *perfPlugin) ID() string { return "perf-monitor" }

func (p *perfPlugin) Start(ctx context.Context, _ plugin.PCContext) error {
	<-ctx.Done()
	return ctx.Err()
}

func (p *perfPlugin) HandleAction(_ context.Context, _ string, _ json.RawMessage) (any, error) {
	return nil, errors.New("perf-monitor is only supported on Windows")
}
