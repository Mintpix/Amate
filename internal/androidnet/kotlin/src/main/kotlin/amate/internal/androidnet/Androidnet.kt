package amate.internal.androidnet

import dev.mygo.*

// The implementation of package androidnet on Android. The library
// manifest and resources carry the LAN cleartext network policy into the
// merged app manifest.
fun makeNetworkSecurity(): NetworkSecurity = AndroidNetworkSecurity()

private class AndroidNetworkSecurity : NetworkSecurity {
    override fun allowLanCleartext(): Boolean = true
}
