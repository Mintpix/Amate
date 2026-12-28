//go:build android || ios

package main

import "context"

// startLocalDaemon is a no-op on Android/iOS: the mobile client stays
// a pure LAN client with zero daemon dependency — first run lands on
// the onboarding card.
func startLocalDaemon(ctx context.Context) (url, token string, stop func(), err error) {
	return "", "", nil, nil
}

func startLocalDaemonManaged(ctx context.Context, piPath, agyPath string) (url, token string, updatePaths func(pi, agy string), stop func(), err error) {
	return "", "", nil, nil, nil
}

func runDetachedLocalDaemon() int { return 1 }

func startDetachedLocalDaemon(piPath, agyPath string) (url, token string, stop func(), err error) {
	return "", "", nil, nil
}

func killDetachedEndpoint() {}
