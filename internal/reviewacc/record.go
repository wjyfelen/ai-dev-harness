package reviewacc

// WindowTurn 是 Agent 调用之后的一条对话。
type WindowTurn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// GitEvent 是窗口里的一次 git commit / push。
type GitEvent struct {
	Cmd string  `json:"cmd"`
	Ts  *string `json:"ts"`
}

// Anchors 是 review 当时的仓与分支。
type Anchors struct {
	Repo   *string `json:"repo"`
	Branch *string `json:"branch"`
}

// ExtractRecord 是 review-extract 的一行（一次 Agent 调用）。字段与键序固定。
type ExtractRecord struct {
	ID           string       `json:"id"`
	Session      *string      `json:"session"`
	Ts           *string      `json:"ts"`
	Cwd          *string      `json:"cwd"`
	GitBranch    *string      `json:"gitBranch"`
	Description  string       `json:"description"`
	SubagentType any          `json:"subagent_type"`
	Prompt       string       `json:"prompt"`
	Report       *string      `json:"report"`
	ReportSource string       `json:"reportSource"`
	Window       []WindowTurn `json:"window"`
	GitEvents    []GitEvent   `json:"gitEvents"`
	MrUrls       []string     `json:"mrUrls"`
	Shas         []string     `json:"shas"`
	Anchors      Anchors      `json:"anchors"`
}
