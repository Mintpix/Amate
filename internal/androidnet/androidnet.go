// Package androidnet is an Android-only MyGo native module. Its Kotlin
// library contributes AndroidManifest.xml and res/xml resources so the
// built APK permits plain HTTP to LAN daemons (for example
// http://192.168.x.x:7777), not only loopback hosts.
package androidnet

// NetworkSecurity reports the Android network policy contributed by the
// native module. It exists as the module's entry point so MyGo includes
// the library and its manifest/resources in Android builds.
//
//mygo:native
type NetworkSecurity interface {
	// AllowLanCleartext reports whether LAN cleartext HTTP is allowed.
	AllowLanCleartext() bool
}
