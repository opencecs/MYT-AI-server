package main

import (
	"sort"
	"strconv"
	"strings"
)

// sideui_data.go — 原生侧边栏纯数据与校验逻辑（平台无关，便于单元测试）。

type sideLang struct {
	Code string
	Name string
}

func (l sideLang) Label() string {
	if l.Code == "" {
		return l.Name
	}
	return l.Name + " (" + l.Code + ")"
}

// sideLangs 与 ui/side_langs.js 完全一致的 185 项语言表。
var sideLangs = []sideLang{
	{"", "不设置"}, {"ab", "Аҧсуа"}, {"af", "Afrikaans"}, {"ak", "Akan"}, {"am", "አማርኛ"}, {"an", "Aragonés"},
	{"ar", "العربية"}, {"as", "অসমীয়া"}, {"av", "Авар"}, {"ay", "Aymar"}, {"az", "Azərbaycan"},
	{"ba", "Башҡорт"}, {"be", "Беларуская"}, {"bg", "Български"}, {"bh", "भोजपुरी"}, {"bi", "Bislama"},
	{"bm", "Bamanankan"}, {"bn", "বাংলা"}, {"bo", "བོད་སྐད"}, {"br", "Brezhoneg"}, {"bs", "Bosanski"},
	{"ca", "Català"}, {"ce", "Нохчийн"}, {"ch", "Chamorro"}, {"co", "Corsu"}, {"cr", "ᓀᐦᐃᔭᐍᐏᐣ"},
	{"cs", "Čeština"}, {"cu", "Славѣнскъ"}, {"cv", "Чӑвашла"}, {"cy", "Cymraeg"}, {"da", "Dansk"},
	{"de", "Deutsch"}, {"dv", "ދިވެހި"}, {"dz", "རྫོང་ཁ"}, {"ee", "Eʋegbe"}, {"el", "Ελληνικά"},
	{"en", "English"}, {"eo", "Esperanto"}, {"es", "Español"}, {"et", "Eesti"}, {"eu", "Euskara"},
	{"fa", "فارسی"}, {"ff", "Fulfulde"}, {"fi", "Suomi"}, {"fj", "Vosa Vakaviti"}, {"fo", "Føroyskt"},
	{"fr", "Français"}, {"fy", "Frysk"}, {"ga", "Gaeilge"}, {"gd", "Gàidhlig"}, {"gl", "Galego"},
	{"gn", "Avañe'ẽ"}, {"gu", "ગુજરાતી"}, {"gv", "Gaelg"}, {"ha", "Hausa"}, {"he", "עברית"},
	{"hi", "हिन्दी"}, {"ho", "Hiri Motu"}, {"hr", "Hrvatski"}, {"ht", "Kreyòl"}, {"hu", "Magyar"},
	{"hy", "Հայերեն"}, {"hz", "OtsiHerero"}, {"ia", "Interlingua"}, {"id", "Bahasa Indonesia"},
	{"ie", "Interlingue"}, {"ig", "Igbo"}, {"ii", "ꆈꌠꉙ"}, {"ik", "Iñupiaq"}, {"in", "Indonesia"},
	{"io", "Ido"}, {"is", "Íslenska"}, {"it", "Italiano"}, {"iu", "ᐃᓄᒃᑎᑐᑦ"}, {"ja", "日本語"},
	{"jv", "Basa Jawa"}, {"ka", "ქართული"}, {"kg", "Kikongo"}, {"ki", "Gĩkũyũ"}, {"kj", "Kuanyama"},
	{"kk", "Қазақша"}, {"kl", "Kalaallisut"}, {"km", "ខ្មែរ"}, {"kn", "ಕನ್ನಡ"}, {"ko", "한국어"},
	{"kr", "Kanuri"}, {"ks", "कॉशुर"}, {"ku", "Kurdî"}, {"kv", "Коми"}, {"kw", "Kernewek"},
	{"ky", "Кыргызча"}, {"la", "Latina"}, {"lb", "Lëtzebuergesch"}, {"lg", "Luganda"}, {"li", "Limburgs"},
	{"ln", "Lingála"}, {"lo", "ລາວ"}, {"lt", "Lietuvių"}, {"lu", "Kiluba"}, {"lv", "Latviešu"},
	{"mg", "Malagasy"}, {"mh", "Kajin M̧ajeļ"}, {"mi", "Te Reo Māori"}, {"mk", "Македонски"},
	{"ml", "മലയാളം"}, {"mn", "Монгол"}, {"mo", "Moldovenească"}, {"mr", "मराठी"}, {"ms", "Bahasa Melayu"},
	{"mt", "Malti"}, {"my", "ဗမာစာ"}, {"na", "Dorerin Naoero"}, {"nb", "Norsk Bokmål"},
	{"nd", "isiNdebele"}, {"ne", "नेपाली"}, {"ng", "Oshiwambo"}, {"nl", "Nederlands"}, {"nn", "Norsk Nynorsk"},
	{"no", "Norsk"}, {"nr", "isiNdebele"}, {"nv", "Diné bizaad"}, {"ny", "Chichewa"}, {"oc", "Occitan"},
	{"oj", "ᐊᓂᔑᓈᐯᒧᐎᓐ"}, {"om", "Afaan Oromoo"}, {"or", "ଓଡ଼ିଆ"}, {"os", "Ирон"}, {"pa", "ਪੰਜਾਬੀ"},
	{"pi", "पालि"}, {"pl", "Polski"}, {"ps", "پښتو"}, {"pt", "Português"}, {"qu", "Runasimi"},
	{"rm", "Rumantsch"}, {"rn", "Kirundi"}, {"ro", "Română"}, {"ru", "Русский"}, {"rw", "Kinyarwanda"},
	{"sa", "संस्कृतम्"}, {"sc", "Sardu"}, {"sd", "سنڌي"}, {"se", "Davvisámegiella"}, {"sg", "Sängö"},
	{"si", "සිංහල"}, {"sk", "Slovenčina"}, {"sl", "Slovenščina"}, {"sm", "Gagana Sāmoa"},
	{"sn", "chiShona"}, {"so", "Soomaali"}, {"sq", "Shqip"}, {"sr", "Српски"}, {"ss", "SiSwati"},
	{"st", "Sesotho"}, {"su", "Basa Sunda"}, {"sv", "Svenska"}, {"sw", "Kiswahili"}, {"ta", "தமிழ்"},
	{"te", "తెలుగు"}, {"tg", "Тоҷикӣ"}, {"th", "ไทย"}, {"ti", "ትግርኛ"}, {"tk", "Türkmençe"},
	{"tl", "Filipino"}, {"tn", "Setswana"}, {"to", "Lea Faka-Tonga"}, {"tr", "Türkçe"}, {"ts", "Xitsonga"},
	{"tt", "Татарча"}, {"tw", "Twi"}, {"ty", "Reo Tahiti"}, {"ug", "ئۇيغۇرچە"}, {"uk", "Українська"},
	{"ur", "اردو"}, {"uz", "Oʻzbekcha"}, {"ve", "Tshivenḓa"}, {"vi", "Tiếng Việt"}, {"vo", "Volapük"},
	{"wa", "Walon"}, {"wo", "Wolof"}, {"xh", "isiXhosa"}, {"yi", "ייִדיש"}, {"yo", "Yorùbá"},
	{"za", "Vahcuengh"}, {"zh", "中文"}, {"zu", "isiZulu"},
}

// filterSideLangs 按关键字过滤语言（匹配标签或代码，大小写不敏感）。
func filterSideLangs(query string) []sideLang {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return sideLangs
	}
	out := make([]sideLang, 0, 16)
	for _, l := range sideLangs {
		if strings.Contains(strings.ToLower(l.Label()), q) || strings.Contains(strings.ToLower(l.Code), q) {
			out = append(out, l)
		}
	}
	return out
}

// findSideLangLabel 根据语言代码返回展示文案（空代码返回空串以显示 placeholder）。
func findSideLangLabel(code string) string {
	if code == "" {
		return ""
	}
	for _, l := range sideLangs {
		if l.Code == code {
			return l.Label()
		}
	}
	return code
}

// isValidIPv4 与 side_api.js 的 IPv4 校验完全对齐。
func isValidIPv4(s string) bool {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if len(p) == 0 || len(p) > 3 {
			return false
		}
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return false
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return false
		}
	}
	return true
}

// validateUploadDirInput 校验侧边栏目标目录输入，返回归一化路径与错误提示。
func validateUploadDirInput(raw string) (string, string) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", ""
	}
	if !strings.HasPrefix(v, "/") {
		return "", "目录路径须以 / 开头"
	}
	if stringsContainsPath(v, "..") {
		return "", "路径不能包含 .."
	}
	for _, ch := range v {
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '"' || ch == '\'' || ch == ';' || ch == '&' || ch == '|' || ch == '`' || ch == '$' {
			return "", "路径含非法字符"
		}
	}
	for len(v) > 1 && v[len(v)-1] == '/' {
		v = v[:len(v)-1]
	}
	return v, ""
}

// mergeUploadDirCandidates 合并设备动态目录与静态常用目录（去重排序，默认放首位）。
func mergeUploadDirCandidates(dynamic []string) []sideOption {
	seen := make(map[string]struct{}, len(dynamic)+len(staticUploadDirs))
	merged := make([]string, 0, len(dynamic)+len(staticUploadDirs))
	for _, d := range dynamic {
		if d == "" {
			continue
		}
		if _, ok := seen[d]; !ok {
			seen[d] = struct{}{}
			merged = append(merged, d)
		}
	}
	for _, d := range staticUploadDirs {
		if _, ok := seen[d]; !ok {
			seen[d] = struct{}{}
			merged = append(merged, d)
		}
	}
	sort.Strings(merged)
	opts := make([]sideOption, 0, len(merged)+1)
	opts = append(opts, sideOption{Value: "", Label: "默认 (/sdcard/upload)"})
	for _, d := range merged {
		opts = append(opts, sideOption{Value: d, Label: d})
	}
	return opts
}

// sideOption 通用下拉选项（支持分组与禁用态）。
type sideOption struct {
	Value    string
	Label    string
	Group    string
	Disabled bool
}

// sideAndroidActionOptions 键位映射系统动作下拉选项（与 side_keymap.js 对齐）。
var sideAndroidActionOptions = []sideOption{
	{Value: "back", Label: "返回 (Back)"},
	{Value: "home", Label: "主页 (Home)"},
	{Value: "recent", Label: "多任务 (Recent)"},
	{Value: "volup", Label: "音量+"},
	{Value: "voldown", Label: "音量-"},
}

func kmTypeLabel(typ string) string {
	switch typ {
	case kmTypeTap:
		return "点击"
	case kmTypeDpad:
		return "摇杆"
	case kmTypeAim:
		return "准星"
	case kmTypeFire:
		return "开火"
	case kmTypeSkill:
		return "施法"
	case kmTypeSwipe:
		return "滑动"
	case kmTypeAndroid:
		return "系统"
	default:
		return typ
	}
}

func kmAndroidActionLabel(act string) string {
	for _, o := range sideAndroidActionOptions {
		if o.Value == act {
			return o.Label
		}
	}
	return act
}

func sidePseudoCamValue(src string) string {
	if src == "" || src == camSrcCam {
		return ""
	}
	if strings.HasPrefix(src, "screen:") {
		return src
	}
	return "screen:" + src
}

func splitCamDropdownValue(val string) (camName, src string) {
	if strings.HasPrefix(val, "screen:") {
		return "", strings.TrimPrefix(val, "screen:")
	}
	return val, camSrcCam
}
