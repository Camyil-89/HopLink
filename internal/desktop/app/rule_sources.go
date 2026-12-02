package desktop

const defaultRuleSource = "https://github.com/kyoresuas/ru-direct/releases/latest/download/ru-full.amnezia.json"

func ruleRefreshHours(hours int) int {
	switch hours {
	case 1, 2, 4, 6, 8, 12, 16, 24:
		return hours
	}
	return 6
}
