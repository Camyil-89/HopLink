package desktop

const originalRuleSource = "https://github.com/kyoresuas/ru-direct/releases/latest/download/ru-full.amnezia.json"
const defaultRuleSource = originalRuleSource + "\nhttps://raw.githubusercontent.com/daviddt369/ru-not-ru-domain/main/rule-set/ru-all.json\nhttps://raw.githubusercontent.com/yularzhi/geosite_russia/release/geosite.dat"

func ruleRefreshHours(hours int) int {
	switch hours {
	case 1, 2, 4, 6, 8, 12, 16, 24:
		return hours
	}
	return 6
}
