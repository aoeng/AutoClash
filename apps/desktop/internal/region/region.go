// Package region infers a node's country and city display name from its
// subscription name using a curated alias table. It is a deterministic,
// offline helper: unknown or ambiguous names return empty strings so callers
// can honestly show "region unknown" instead of guessing.
package region

import "strings"

// entry associates aliases with a display country and optional city. CJK
// aliases match as substrings; ASCII aliases match as substrings when they are
// at least three characters, or as whole tokens otherwise.
type entry struct {
	aliases []string
	country string
	city    string
}

var entries = []entry{
	// City-specific aliases first so they win over the enclosing country.
	{[]string{"东京", "tokyo"}, "日本", "东京"},
	{[]string{"大阪", "osaka"}, "日本", "大阪"},
	{[]string{"首尔", "汉城", "seoul"}, "韩国", "首尔"},
	{[]string{"釜山", "busan"}, "韩国", "釜山"},
	{[]string{"洛杉矶", "los angeles", "la-us"}, "美国", "洛杉矶"},
	{[]string{"圣何塞", "圣荷西", "san jose"}, "美国", "圣何塞"},
	{[]string{"西雅图", "seattle"}, "美国", "西雅图"},
	{[]string{"纽约", "new york", "nyc"}, "美国", "纽约"},
	{[]string{"硅谷", "silicon valley"}, "美国", "硅谷"},
	{[]string{"伦敦", "london"}, "英国", "伦敦"},
	{[]string{"法兰克福", "frankfurt"}, "德国", "法兰克福"},
	{[]string{"巴黎", "paris"}, "法国", "巴黎"},
	{[]string{"莫斯科", "moscow"}, "俄罗斯", "莫斯科"},
	{[]string{"悉尼", "sydney"}, "澳大利亚", "悉尼"},
	{[]string{"墨尔本", "melbourne"}, "澳大利亚", "墨尔本"},
	{[]string{"温哥华", "vancouver"}, "加拿大", "温哥华"},
	{[]string{"多伦多", "toronto"}, "加拿大", "多伦多"},
	{[]string{"阿姆斯特丹", "amsterdam"}, "荷兰", "阿姆斯特丹"},
	{[]string{"孟买", "mumbai"}, "印度", "孟买"},
	{[]string{"迪拜", "dubai"}, "阿联酋", "迪拜"},
	{[]string{"曼谷", "bangkok"}, "泰国", "曼谷"},
	{[]string{"马尼拉", "manila"}, "菲律宾", "马尼拉"},

	// Country aliases.
	{[]string{"香港", "hong kong", "hongkong", "hkg", "hk"}, "香港", ""},
	{[]string{"台湾", "臺灣", "台灣", "taiwan", "taipei", "tw"}, "台湾", ""},
	{[]string{"日本", "japan", "jp"}, "日本", ""},
	{[]string{"韩国", "南韩", "korea", "kr"}, "韩国", ""},
	{[]string{"新加坡", "singapore", "sg"}, "新加坡", ""},
	{[]string{"美国", "美國", "usa", "united states", "america", "us"}, "美国", ""},
	{[]string{"英国", "英國", "britain", "england", "united kingdom", "uk"}, "英国", ""},
	{[]string{"德国", "德國", "germany", "de"}, "德国", ""},
	{[]string{"法国", "法國", "france", "fr"}, "法国", ""},
	{[]string{"俄罗斯", "俄羅斯", "russia", "ru"}, "俄罗斯", ""},
	{[]string{"加拿大", "canada", "ca"}, "加拿大", ""},
	{[]string{"澳大利亚", "澳洲", "australia", "au"}, "澳大利亚", ""},
	{[]string{"荷兰", "荷蘭", "netherlands", "nl"}, "荷兰", ""},
	{[]string{"印度", "india", "in"}, "印度", ""},
	{[]string{"阿联酋", "uae", "阿拉伯", "arab"}, "阿联酋", ""},
	{[]string{"泰国", "泰國", "thailand", "th"}, "泰国", ""},
	{[]string{"越南", "vietnam", "vn"}, "越南", ""},
	{[]string{"马来西亚", "马来", "malaysia", "my"}, "马来西亚", ""},
	{[]string{"菲律宾", "philippines", "ph"}, "菲律宾", ""},
	{[]string{"印度尼西亚", "印尼", "indonesia", "id"}, "印度尼西亚", ""},
	{[]string{"巴西", "brazil", "br"}, "巴西", ""},
	{[]string{"土耳其", "turkey", "tr"}, "土耳其", ""},
	{[]string{"意大利", "italy", "it"}, "意大利", ""},
	{[]string{"西班牙", "spain", "es"}, "西班牙", ""},
	{[]string{"阿根廷", "argentina", "ar"}, "阿根廷", ""},
	{[]string{"墨西哥", "mexico", "mx"}, "墨西哥", ""},
	{[]string{"波兰", "poland", "pl"}, "波兰", ""},
}

// Infer returns inferred country and city display names, or empty strings when
// the name carries no recognized alias.
func Infer(name string) (country, city string) {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, entry := range entries {
		if matchesAny(lower, entry.aliases) {
			return entry.country, entry.city
		}
	}
	return "", ""
}

func matchesAny(name string, aliases []string) bool {
	for _, alias := range aliases {
		if alias == "" {
			continue
		}
		if isASCII(alias) {
			if len(alias) >= 3 {
				if strings.Contains(name, alias) {
					return true
				}
				continue
			}
			if tokenMatch(name, alias) {
				return true
			}
			continue
		}
		if strings.Contains(name, alias) {
			return true
		}
	}
	return false
}

func tokenMatch(name, alias string) bool {
	for _, token := range tokenize(name) {
		if token == alias {
			return true
		}
	}
	return false
}

func tokenize(name string) []string {
	return strings.FieldsFunc(name, func(r rune) bool {
		isLower := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		return !isLower && !isDigit
	})
}

func isASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] >= 0x80 {
			return false
		}
	}
	return true
}
