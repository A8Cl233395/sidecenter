//go:build !windows

package main

import "context"

func runWithTray(ctx context.Context, _ context.CancelFunc, _ <-chan struct{}, _, _ string, onReady func(setStatus func(bool))) {
	onReady(func(bool) {})
	<-ctx.Done()
}
