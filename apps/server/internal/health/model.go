package health

import "time"

type Area string

const (
	AreaSettings Area = "settings"
	AreaAgents   Area = "agents"
	AreaSources  Area = "sources"
	AreaOutputs  Area = "outputs"

	AreaIntegrations Area = "integrations"
)

type Severity string

const (
	// SeverityError means something does not work.
	SeverityError Severity = "error"
	// SeverityWarning means it works, but not as well as it could, or it will break.
	SeverityWarning Severity = "warning"
	// SeverityInfo is something turned off on purpose or not set up yet.
	SeverityInfo Severity = "info"
)

// Issue is one problem, with what to do about it. Subject is the setting or the name of the agent, source, output or
// integration.
type Issue struct {
	Area     Area     `json:"area"`
	Severity Severity `json:"severity"`
	Subject  string   `json:"subject"`
	Message  string   `json:"message"`
	Fix      string   `json:"fix"`
	// Link is the page of the app where it is fixed; empty for settings in the environment.
	Link string `json:"link"`
}

type Report struct {
	Issues    []Issue   `json:"issues"`
	Errors    int       `json:"errors"`
	Warnings  int       `json:"warnings"`
	CheckedAt time.Time `json:"checked_at"`
}
