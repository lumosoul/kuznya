package awake

import "os/exec"

// Hold удерживает компьютер от сна, пока не вызовут возвращённую функцию.
func Hold() func() { return tether(exec.Command("/usr/bin/caffeinate", "-dis", "/bin/cat")) }
