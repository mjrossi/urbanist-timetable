package app

import "github.com/mjrossi/urbanist-timetable/internal/config"

// ClockState is how the clock is doing.
type ClockState struct {
	// Running reports that boards are being pushed. With Unset or Failed too,
	// they are those of an earlier configuration.
	Running bool
	// Sent is whether the clock has taken a push, and Failing whether it did
	// not take the last one.
	Sent, Failing bool
	// Unset lists the variables that the latest configuration needs and the
	// environment lacks.
	Unset []string
	// Failed reports another problem with the latest configuration.
	Failed bool
	Quota  []config.QuotaUse
}
