//go:build !allinone

package main

import "context"

func registerEmbeddedServerFlags() {}

func startEmbeddedServer(_ context.Context, _ string, insecure bool) (string, bool, func(), error) {
	return "", insecure, func() {}, nil
}
