package httpapi

import (
	"net/http"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/app"
)

type statusBody struct {
	Configuration configurationBody `json:"configuration"`
	Clock         clockBody         `json:"clock"`
	Quota         []quotaBody       `json:"quota"`
	// Keys are the variables that the boards' systems need.
	Keys []app.Key `json:"keys,omitempty"`
}

type configurationBody struct {
	LoadedAt time.Time `json:"loaded_at"`
	Error    string    `json:"error,omitempty"`
	// Unset is the variables that the environment lacks.
	Unset []string `json:"unset,omitempty"`
}

type clockBody struct {
	State string `json:"state"`
	// Sent is whether the clock has taken anything yet.
	Sent  bool     `json:"sent"`
	Unset []string `json:"unset,omitempty"`
	Error string   `json:"error,omitempty"`
}

type quotaBody struct {
	Systems  []string `json:"systems"`
	Requests int      `json:"requests_per_month"`
	Quota    int      `json:"quota"`
	Over     bool     `json:"over"`
}

func (a *api) status(*http.Request) (any, error) {
	body := statusBody{
		Configuration: configurationBody{LoadedAt: a.loadedAt, Error: a.newer, Unset: a.App.UnsetIn(a.File)},
		Quota:         []quotaBody{},
		Keys:          a.App.Keys(a.File),
	}
	if a.mistaken() {
		body.Configuration.Error = a.words().mistake()
	}
	if a.Guest {
		body.Configuration.Unset, body.Keys = nil, nil
	}
	var c app.ClockState
	if a.Clock != nil {
		c = a.Clock()
	}
	body.Clock = clockFor(c)
	if a.newer != "" && c.Running {
		body.Clock.State = "kept"
	}
	for _, q := range c.Quota {
		body.Quota = append(body.Quota, quotaBody{Systems: q.Providers, Requests: q.Requests, Quota: q.Quota, Over: q.Over()})
	}
	return body, nil
}

func clockFor(c app.ClockState) clockBody {
	var w words // a guest has no clock
	body := clockBody{Unset: c.Unset, Sent: c.Sent}
	if len(c.Unset) > 0 {
		body.Error = w.notSet(c.Unset)
	} else if c.Failed {
		body.Error = "The clock cannot use the configuration." + w.seeLog()
	}
	switch {
	case c.Running && body.Error != "":
		// It still shows the boards of an earlier configuration.
		body.State = "kept"
	case c.Running && c.Failing:
		body.State = "failing"
		body.Error = "The clock does not take what it is sent. Check its address, and that it is on." + w.seeLog()
	case c.Running:
		body.State = "running"
	case body.Error != "":
		body.State = "not started"
	default:
		body.State = "off"
	}
	return body
}
