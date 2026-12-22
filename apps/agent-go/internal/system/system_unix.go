//go:build !windows

package system

const Platform = "unix (systemd)"

func RestartService(service string) (any, error) {
	return run("systemctl", "restart", service)
}
