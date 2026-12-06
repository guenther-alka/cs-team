package osacct

import "time"

// execTimeout: Obergrenze fuer Systembefehle (useradd, smbadm, smbpasswd, getent ...).
const execTimeout = 60 * time.Second
