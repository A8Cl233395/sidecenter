//go:build !windows

package pc

import (
	"context"
	"errors"
)

type smtcClient struct{}

func newSMTCClient() *smtcClient { return &smtcClient{} }

func (c *smtcClient) Close() {}

func (c *smtcClient) Poll(_ context.Context) (MediaState, error) {
	return MediaState{}, errors.New("SMTC is only supported on Windows")
}

func (c *smtcClient) Action(_ context.Context, _ string) (bool, MediaState, error) {
	return false, MediaState{}, errors.New("SMTC is only supported on Windows")
}
