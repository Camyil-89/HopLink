package stats

// RulesStats stores only aggregate metadata, never the rule payload.
type RulesStats struct {
	Total        int    `json:"total"`
	Domains      int    `json:"domains"`
	IPs          int    `json:"ips"`
	Keywords     int    `json:"keywords"`
	Regexps      int    `json:"regexps"`
	Duplicates   int    `json:"duplicates"`
	Sources      int    `json:"sources"`
	IPIndexBytes int    `json:"ipIndexBytes"`
	Pending      bool   `json:"pending"`
	AppliedAt    string `json:"appliedAt,omitempty"`
	CheckedAt    string `json:"checkedAt,omitempty"`
	NextCheckAt  string `json:"nextCheckAt,omitempty"`
	LastError    string `json:"lastError,omitempty"`
}

func (c *Collector) SetRules(value RulesStats) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.rules = &value
	c.mu.Unlock()
}
