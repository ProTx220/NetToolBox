package driver

// Shell: the device takes SSH logins. The core makes the connection itself; the driver only says
// where and as whom, so the password never has to reach the UI.
type Shell interface {
	ShellTarget() ShellTarget
}

type ShellTarget struct {
	Host     string // without the port
	Port     int
	User     string
	Password string // the device's saved password; "" = the person types one
}

// ShellChecker: the device's command line tells of a mistake in words and not with an exit code.
type ShellChecker interface {
	// ShellError finds the mistake in what a command printed; "" when there is none.
	ShellError(output string) string
}
