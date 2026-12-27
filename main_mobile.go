//go:build android || ios

package main

import "context"

// startLocalDaemon is a no-op on Android/iOS: the mobile client stays
// a pure LAN client with zero daemon dependency — first run lands on
// the onboarding card.
func startLocalDaemon(ctx context.Context) (url, token string, stop func(), err error) {
	return "", "", nil, nil
}
