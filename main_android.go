//go:build android

package main

// The Android native module contributes the merged manifest and network
// security resource that allow LAN cleartext HTTP to amated.
import _ "amate/internal/androidnet"
