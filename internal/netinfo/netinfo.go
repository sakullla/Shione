// Package netinfo creates user-facing descriptions without exposing host addresses.
package netinfo

import (
	"fmt"
	mmdb "github.com/oschwald/maxminddb-golang"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"sync"
)

// Databases is one immutable pair of geo databases. The zero value has no
// databases and only formats the addresses it is given.
type Databases struct{ country, asn *mmdb.Reader }

// Open loads the given database files; an empty path skips that database.
// Long-running services should prefer Manager, which also falls back to
// downloaded and image databases and refreshes them.
func Open(countryPath, asnPath string) (Databases, error) {
	var d Databases
	for _, entry := range []struct {
		path string
		kind string
		db   **mmdb.Reader
	}{{countryPath, KindCountry, &d.country}, {asnPath, KindASN, &d.asn}} {
		if entry.path == "" {
			continue
		}
		reader, err := openDatabase(entry.path, entry.kind)
		if err != nil {
			return d, err
		}
		*entry.db = reader
	}
	return d, nil
}

// HasCountry reports whether a country database is loaded.
func (d Databases) HasCountry() bool { return d.country != nil }

// HasASN reports whether an ASN database is loaded.
func (d Databases) HasASN() bool { return d.asn != nil }

type Network struct {
	Family       string `json:"family"`
	Country      string `json:"country,omitempty"`
	ASN          uint32 `json:"asn,omitempty"`
	Organization string `json:"organization,omitempty"`
	Detail       string `json:"detail,omitempty"`
	CIDR         string `json:"cidr"`
}

func (n Network) String() string {
	parts := []string{}
	if n.Country != "" {
		parts = append(parts, Region(n.Country))
	} else {
		parts = append(parts, "地区未知")
	}
	if n.ASN > 0 {
		parts = append(parts, fmt.Sprintf("AS%d", n.ASN))
	}
	if n.CIDR != "" {
		parts = append(parts, n.CIDR)
	}
	return strings.Join(parts, " · ")
}

// Report the canonical network prefix with host bits cleared.
func (d Databases) Describe(ip netip.Addr, country string) Network {
	ip = ip.Unmap().WithZone("")
	n := Network{Family: "IPv6", Country: country}
	bits := 48
	if ip.Is4() {
		n.Family = "IPv4"
		bits = 24
	}
	prefix := netip.PrefixFrom(ip, bits).Masked()
	n.CIDR = prefix.String()
	addr := net.IP(ip.AsSlice())
	if n.Country == "未知" || n.Country == "XX" {
		n.Country = ""
	} else if len(strings.TrimSpace(n.Country)) == 2 {
		if canon := CanonicalCountry(n.Country); canon != "" {
			n.Country = canon
		}
	}
	if d.country != nil && n.Country == "" {
		var row struct {
			City struct {
				Names map[string]string `maxminddb:"names"`
			} `maxminddb:"city"`
			Subdivisions []struct {
				Names map[string]string `maxminddb:"names"`
			} `maxminddb:"subdivisions"`
			Country struct {
				ISO string `maxminddb:"iso_code"`
			} `maxminddb:"country"`
			Registered struct {
				ISO string `maxminddb:"iso_code"`
			} `maxminddb:"registered_country"`
		}
		if err := d.country.Lookup(addr, &row); err == nil {
			// meta-rules-dat country.mmdb may carry lower-case codes or list
			// names such as PRIVATE; only real country codes are kept.
			n.Country = tagCountry(row.Country.ISO)
			if n.Country == "" {
				n.Country = tagCountry(row.Registered.ISO)
			}
			var areas []string
			for _, sub := range row.Subdivisions {
				if name := placeName(sub.Names); name != "" {
					areas = append(areas, name)
				}
			}
			if city := placeName(row.City.Names); city != "" && (len(areas) == 0 || areas[len(areas)-1] != city) {
				areas = append(areas, city)
			}
			n.Detail = strings.Join(areas, " · ")
		} else {
			// Meta-geoip0 stores a single country as a string and tagged ranges as arrays.
			var value any
			if d.country.Lookup(addr, &value) == nil {
				switch v := value.(type) {
				case string:
					n.Country = tagCountry(v)
				case []any:
					for _, tag := range v {
						if s, ok := tag.(string); ok {
							if iso := tagCountry(s); iso != "" {
								n.Country = iso
								break
							}
						}
					}
				}
			}
		}
	}
	if d.asn != nil {
		var row struct {
			Number uint32 `maxminddb:"autonomous_system_number"`
			Org    string `maxminddb:"autonomous_system_organization"`
		}
		if d.asn.Lookup(addr, &row) == nil {
			n.ASN = row.Number
			n.Organization = row.Org
			if n.Organization == fmt.Sprintf("AS%d", n.ASN) {
				n.Organization = ""
			}
		}
	}
	return n
}

func placeName(names map[string]string) string {
	if s := names["zh-CN"]; s != "" {
		return s
	}
	return names["en"]
}
func tagCountry(tag string) string {
	tag = strings.ToUpper(strings.TrimSpace(tag))
	if len(tag) == 2 && tag[0] >= 'A' && tag[0] <= 'Z' && tag[1] >= 'A' && tag[1] <= 'Z' && tag != "XX" {
		if tag == "UK" {
			return "GB"
		}
		return tag
	}
	return ""
}

var ipv6Tokens = regexp.MustCompile(`[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]+(%[[:alnum:]_.-]+)?`)
var ipv4Tokens = regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`)

// Mask accepts address literals embedded in URLs, errors, labels and socket endpoints.
func Mask(s string) string {
	s = ipv6Tokens.ReplaceAllStringFunc(s, func(raw string) string {
		v := strings.TrimRight(raw, ".")
		// A label ending in a hex digit (e.g. "node:") may adjoin the address.
		for start := 0; start < len(v); {
			if ip, err := netip.ParseAddr(v[start:]); err == nil && ip.Is6() {
				label := "〔IPv6〕"
				if ip.Unmap().Is4() {
					label = "〔IPv4〕"
				}
				return v[:start] + label + raw[len(v):]
			}
			next := strings.IndexByte(v[start:], ':')
			if next < 0 {
				break
			}
			start += next + 1
		}
		return raw
	})
	return ipv4Tokens.ReplaceAllStringFunc(s, func(v string) string {
		if _, err := netip.ParseAddr(v); err == nil {
			return "〔IPv4〕"
		}
		return v
	})
}

// shortRegionZH overrides verbose CLDR formal names (such as
// "中国香港特别行政区" or "阿拉伯联合酋长国") with concise display names.
var shortRegionZH = map[string]string{
	"HK": "香港",
	"MO": "澳门",
	"TW": "台湾",
	"CN": "中国",
	"GB": "英国",
	"KR": "韩国",
	"KP": "朝鲜",
	"US": "美国",
	"JP": "日本",
	"SG": "新加坡",
	"RU": "俄罗斯",
	"VN": "越南",
	"AE": "阿联酋",
	"SA": "沙特",
	"ID": "印尼",
	"PS": "巴勒斯坦",
	"BA": "波黑",
	"CF": "中非",
	"DO": "多米尼加",
	"CD": "刚果(金)",
	"CG": "刚果(布)",
	"VG": "英属维尔京",
	"VI": "美属维尔京",
}

// shortRegionEN overrides verbose CLDR English formal names (such as
// "Hong Kong SAR China" or "United Arab Emirates") with concise display names.
var shortRegionEN = map[string]string{
	"HK": "Hong Kong",
	"MO": "Macau",
	"TW": "Taiwan",
	"GB": "United Kingdom",
	"US": "United States",
	"KR": "South Korea",
	"AE": "UAE",
	"MM": "Myanmar",
	"PS": "Palestine",
}

// CanonicalCountry returns the canonical ISO 3166-1 alpha-2 country code for
// code (mapping aliases such as "UK"/"uk" to "GB"), or "" if unrecognized.
func CanonicalCountry(code string) string {
	code = tagCountry(code)
	if code == "" {
		return ""
	}
	r, err := language.ParseRegion(code)
	if err != nil || !r.IsCountry() {
		return ""
	}
	canonical := r.Canonicalize().String()
	if canonical == "UK" {
		canonical = "GB"
	}
	if len(canonical) != 2 || canonical == "XX" {
		return ""
	}
	return canonical
}

var (
	countryNameIndexOnce sync.Once
	countryNameIndex     map[string]string
)

func initCountryNameIndex() {
	m := map[string]string{
		"us":                       "US",
		"usa":                      "US",
		"united states":            "US",
		"united states of america": "US",
		"uk":                       "GB",
		"united kingdom":           "GB",
		"great britain":            "GB",
		"hong kong":                "HK",
		"hong kong sar":            "HK",
		"hong kong sar china":      "HK",
		"macau":                    "MO",
		"macau sar":                "MO",
		"macau sar china":          "MO",
		"macao":                    "MO",
		"macao sar":                "MO",
		"macao sar china":          "MO",
		"taiwan":                   "TW",
		"korea":                    "KR",
		"south korea":              "KR",
		"republic of korea":        "KR",
		"russia":                   "RU",
		"russian federation":       "RU",
		"turkey":                   "TR",
		"türkiye":                  "TR",
		"turkiye":                  "TR",
		"czech republic":           "CZ",
		"czechia":                  "CZ",
		"vietnam":                  "VN",
		"viet nam":                 "VN",
		"uae":                      "AE",
		"united arab emirates":     "AE",
	}
	enNamer := display.English.Regions()
	zhNamer := display.Chinese.Regions()
	for a := 'A'; a <= 'Z'; a++ {
		for b := 'A'; b <= 'Z'; b++ {
			code := string([]byte{byte(a), byte(b)})
			canon := CanonicalCountry(code)
			if canon == "" {
				continue
			}
			r, err := language.ParseRegion(canon)
			if err != nil {
				continue
			}
			for _, name := range []string{
				enNamer.Name(r),
				zhNamer.Name(r),
				shortRegionEN[canon],
				shortRegionZH[canon],
			} {
				key := strings.ToLower(strings.TrimSpace(name))
				if key != "" && key != strings.ToLower(canon) {
					if _, exists := m[key]; !exists {
						m[key] = canon
					}
				}
			}
		}
	}
	countryNameIndex = m
}

// CountryCodeFromName resolves an ISO alpha-2 code OR a human-readable country
// / region name (e.g. "Germany", "United States", "Hong Kong", or "Frankfurt, Germany")
// into its canonical ISO 3166-1 alpha-2 country code.
func CountryCodeFromName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	if canon := CanonicalCountry(trimmed); canon != "" {
		return canon
	}
	countryNameIndexOnce.Do(initCountryNameIndex)
	if cc, ok := countryNameIndex[strings.ToLower(trimmed)]; ok {
		return cc
	}
	// Handle Google SWML strings like "San Jose, California, United States".
	if strings.Contains(trimmed, ",") {
		parts := strings.Split(trimmed, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			seg := strings.TrimSpace(parts[i])
			if seg == "" {
				continue
			}
			if canon := CanonicalCountry(seg); canon != "" {
				return canon
			}
			if cc, ok := countryNameIndex[strings.ToLower(seg)]; ok {
				return cc
			}
		}
	}
	return ""
}

// currencyRegionEntry maps common 3-letter ISO 4217 currency codes (such as
// Steam store priceCurrency values) to user-friendly region display metadata
// without relaxing the strict 2-letter ISO validation of CanonicalCountry.
type currencyRegionEntry struct {
	country string // 2-letter ISO country code when single-country; "" for multi-country (e.g. EUR)
	flag    string // explicit flag override when country is "" (e.g. "🇪🇺")
	zh      string // concise Chinese area name
	en      string // concise English area name
}

var currencyRegions = map[string]currencyRegionEntry{
	"USD": {country: "US", zh: "美国", en: "United States"},
	"JPY": {country: "JP", zh: "日本", en: "Japan"},
	"HKD": {country: "HK", zh: "香港", en: "Hong Kong"},
	"TWD": {country: "TW", zh: "台湾", en: "Taiwan"},
	"GBP": {country: "GB", zh: "英国", en: "United Kingdom"},
	"EUR": {flag: "🇪🇺", zh: "欧元区", en: "Eurozone"},
	"SGD": {country: "SG", zh: "新加坡", en: "Singapore"},
	"KRW": {country: "KR", zh: "韩国", en: "South Korea"},
	"CNY": {country: "CN", zh: "中国", en: "China"},
	"CAD": {country: "CA", zh: "加拿大", en: "Canada"},
	"AUD": {country: "AU", zh: "澳大利亚", en: "Australia"},
	"NZD": {country: "NZ", zh: "新西兰", en: "New Zealand"},
	"TRY": {country: "TR", zh: "土耳其", en: "Turkey"},
	"ARS": {country: "AR", zh: "阿根廷", en: "Argentina"},
	"UAH": {country: "UA", zh: "乌克兰", en: "Ukraine"},
	"BRL": {country: "BR", zh: "巴西", en: "Brazil"},
	"RUB": {country: "RU", zh: "俄罗斯", en: "Russia"},
	"INR": {country: "IN", zh: "印度", en: "India"},
	"IDR": {country: "ID", zh: "印尼", en: "Indonesia"},
	"MYR": {country: "MY", zh: "马来西亚", en: "Malaysia"},
	"PHP": {country: "PH", zh: "菲律宾", en: "Philippines"},
	"THB": {country: "TH", zh: "泰国", en: "Thailand"},
	"VND": {country: "VN", zh: "越南", en: "Vietnam"},
	"PLN": {country: "PL", zh: "波兰", en: "Poland"},
	"CHF": {country: "CH", zh: "瑞士", en: "Switzerland"},
	"MXN": {country: "MX", zh: "墨西哥", en: "Mexico"},
	"CLP": {country: "CL", zh: "智利", en: "Chile"},
	"COP": {country: "CO", zh: "哥伦比亚", en: "Colombia"},
	"PEN": {country: "PE", zh: "秘鲁", en: "Peru"},
	"KZT": {country: "KZ", zh: "哈萨克斯坦", en: "Kazakhstan"},
	"SAR": {country: "SA", zh: "沙特", en: "Saudi Arabia"},
	"AED": {country: "AE", zh: "阿联酋", en: "UAE"},
	"ILS": {country: "IL", zh: "以色列", en: "Israel"},
	"ZAR": {country: "ZA", zh: "南非", en: "South Africa"},
	"NOK": {country: "NO", zh: "挪威", en: "Norway"},
	"SEK": {country: "SE", zh: "瑞典", en: "Sweden"},
	"DKK": {country: "DK", zh: "丹麦", en: "Denmark"},
	"UYU": {country: "UY", zh: "乌拉圭", en: "Uruguay"},
	"CRC": {country: "CR", zh: "哥斯达黎加", en: "Costa Rica"},
	"QAR": {country: "QA", zh: "卡塔尔", en: "Qatar"},
	"KWD": {country: "KW", zh: "科威特", en: "Kuwait"},
}

// CanonicalCurrency returns the canonical uppercase 3-letter ISO 4217 currency
// code when recognized (e.g. "usd" -> "USD"), or "" otherwise.
func CanonicalCurrency(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) != 3 {
		return ""
	}
	if _, ok := currencyRegions[code]; ok {
		return code
	}
	return ""
}

// CurrencyCountry returns the associated 2-letter ISO country code for a
// single-country currency (e.g. "JPY" -> "JP"), or "" for multi-country or
// unknown currencies (such as "EUR").
func CurrencyCountry(code string) string {
	curr := CanonicalCurrency(code)
	if curr == "" {
		return ""
	}
	return currencyRegions[curr].country
}

// CurrencyFlag returns the display flag emoji for a known 3-letter currency
// code (e.g. "USD" -> "🇺🇸", "EUR" -> "🇪🇺"), or "" if unknown.
func CurrencyFlag(code string) string {
	curr := CanonicalCurrency(code)
	if curr == "" {
		return ""
	}
	entry := currencyRegions[curr]
	if entry.flag != "" {
		return entry.flag
	}
	return Flag(entry.country)
}

// CurrencyBadge returns a compact flag + currency badge (e.g. "🇯🇵 JPY", "🇪🇺 EUR")
// suitable for matrix cells and unlock summaries, or "" if unknown.
func CurrencyBadge(code string) string {
	curr := CanonicalCurrency(code)
	if curr == "" {
		return ""
	}
	if flag := CurrencyFlag(curr); flag != "" {
		return flag + " " + curr
	}
	return curr
}

// CurrencyRegion returns a friendly Chinese area + currency display string
// (e.g. "🇯🇵 日本 (JPY)", "🇪🇺 欧元区 (EUR)"), or "" if unknown.
func CurrencyRegion(code string) string {
	curr := CanonicalCurrency(code)
	if curr == "" {
		return ""
	}
	entry := currencyRegions[curr]
	flag := CurrencyFlag(curr)
	if flag != "" {
		return flag + " " + entry.zh + " (" + curr + ")"
	}
	return entry.zh + " (" + curr + ")"
}

// CurrencyRegionEN returns a friendly English area + currency display string
// (e.g. "🇯🇵 Japan (JPY)", "🇪🇺 Eurozone (EUR)"), or "" if unknown.
func CurrencyRegionEN(code string) string {
	curr := CanonicalCurrency(code)
	if curr == "" {
		return ""
	}
	entry := currencyRegions[curr]
	flag := CurrencyFlag(curr)
	if flag != "" {
		return flag + " " + entry.en + " (" + curr + ")"
	}
	return entry.en + " (" + curr + ")"
}

func Flag(code string) string {
	code = CanonicalCountry(code)
	if code == "" {
		return ""
	}
	return string([]rune{0x1f1e6 + rune(code[0]-'A'), 0x1f1e6 + rune(code[1]-'A')})
}

// RegionName returns a concise Chinese region name for an ISO country code,
// or a friendly currency area name for known 3-letter currency codes.
func RegionName(code string) string {
	canon := CanonicalCountry(code)
	if canon == "" {
		if curr := CanonicalCurrency(code); curr != "" {
			return currencyRegions[curr].zh + " (" + curr + ")"
		}
		return code
	}
	if short, ok := shortRegionZH[canon]; ok {
		return short
	}
	r, err := language.ParseRegion(canon)
	if err != nil {
		return canon
	}
	if name := display.Chinese.Regions().Name(r); name != "" {
		return name
	}
	return canon
}

// RegionNameEN returns a concise English region name for an ISO country code,
// or a friendly currency area name for known 3-letter currency codes.
func RegionNameEN(code string) string {
	canon := CanonicalCountry(code)
	if canon == "" {
		if curr := CanonicalCurrency(code); curr != "" {
			return currencyRegions[curr].en + " (" + curr + ")"
		}
		return code
	}
	if short, ok := shortRegionEN[canon]; ok {
		return short
	}
	r, err := language.ParseRegion(canon)
	if err != nil {
		return canon
	}
	if name := display.English.Regions().Name(r); name != "" {
		return name
	}
	return canon
}

func Region(code string) string {
	flag := Flag(code)
	if flag == "" {
		if cur := CurrencyRegion(code); cur != "" {
			return cur
		}
		return code
	}
	return flag + " " + RegionName(code)
}

func RegionEN(code string) string {
	flag := Flag(code)
	if flag == "" {
		if cur := CurrencyRegionEN(code); cur != "" {
			return cur
		}
		return code
	}
	return flag + " " + RegionNameEN(code)
}
