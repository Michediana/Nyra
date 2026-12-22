package system

const Platform = "windows"

// RestartService: il nome è già validato dallo schema (niente spazi, virgolette
// o metacaratteri), quindi non può alterare la riga ricostruita da -Command.
func RestartService(service string) (any, error) {
	return run("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"Restart-Service", "-Name", service, "-ErrorAction", "Stop")
}
