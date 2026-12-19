//go:build linux

package security

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// RestrictPackageNetwork limits TCP connects to the transient loopback registry's high port.
// It requires Landlock ABI 4 and a thread already locked by RestrictCommandFilesystem.
// The Pod's destination policy remains mandatory since Landlock only checks ports.
// RestrictPackageNetwork ограничивает TCP-подключения высоким портом временного локального реестра.
// Требует Landlock ABI 4 и поток, закреплённый RestrictCommandFilesystem. Политика адресов
// Pod обязательна, так как Landlock проверяет только порт.
func RestrictPackageNetwork(port int) error {
	const netPortRule = 2
	if port < 1024 || port > 65535 {
		return errCommandFilesystem
	}
	attr := unix.LandlockRulesetAttr{Handled_access_net: unix.LANDLOCK_ACCESS_NET_CONNECT_TCP | unix.LANDLOCK_ACCESS_NET_BIND_TCP}
	rules, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), 16, 0)
	if errno != 0 {
		return errCommandFilesystem
	}
	defer unix.Close(int(rules))
	rule := struct{ access, port uint64 }{unix.LANDLOCK_ACCESS_NET_CONNECT_TCP, uint64(port)}
	if _, _, errno = unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, rules, netPortRule, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
		return errCommandFilesystem
	}
	if _, _, errno = unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rules, 0, 0); errno != 0 {
		return errCommandFilesystem
	}
	return nil
}
