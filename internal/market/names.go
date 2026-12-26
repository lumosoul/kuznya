package market

import (
	"regexp"
	"strings"
)

// Имена одного и того же изделия различаются от источника к источнику:
// «12th Gen Intel(R) Core(TM) i7-12700H» в /proc/cpuinfo и «12th Gen Intel
// Core i7-12700H» в результатах Blender. CPUName и GPUName приводят их к
// общему виду. Одни и те же функции используются и при сборке каталога, и при
// поиске в нём, поэтому разойтись они не могут.

var (
	reMarks      = regexp.MustCompile(`(?i)\((?:r|tm|c|™|®)\)|[®™]`)
	reSpaces     = regexp.MustCompile(`\s+`)
	reAtClock    = regexp.MustCompile(`@.*$`)
	reWithRadeon = regexp.MustCompile(`(?i)\bw(?:ith|/)\s*(?:amd\s+)?radeon.*$`)
	reGen        = regexp.MustCompile(`(?i)\b\d+(?:st|nd|rd|th) gen\b`)
	reCores      = regexp.MustCompile(`(?i)\b(?:\d+|dual|triple|quad|six|eight|twelve|sixteen)[- ]cores?\b`)
	reCPUWords   = regexp.MustCompile(`(?i)\b(?:cpu|processor|apu|genuine|authenticamd)\b`)
	reGHz        = regexp.MustCompile(`(?i)\b\d+(?:\.\d+)?\s*ghz\b`)
)

// CPUName возвращает каноническое имя процессора.
func CPUName(raw string) string {
	x := strings.ReplaceAll(raw, "\u00a0", " ")
	x = reMarks.ReplaceAllString(x, "")
	x = reAtClock.ReplaceAllString(x, "")
	x = reWithRadeon.ReplaceAllString(x, "")
	x = reGen.ReplaceAllString(x, "")
	x = reCores.ReplaceAllString(x, "")
	x = reCPUWords.ReplaceAllString(x, "")
	x = reGHz.ReplaceAllString(x, "")
	x = strings.ReplaceAll(x, ",", " ")
	return strings.Trim(reSpaces.ReplaceAllString(x, " "), " -")
}

var (
	reZluda       = regexp.MustCompile(`(?i)\[zluda\]`)
	reDisplayTail = regexp.MustCompile(`(?i)\s*\(display\)\s*$`)
	reHexTag      = regexp.MustCompile(`(?i)[\[(]0x[0-9a-f]+[\])]`)
	reBracket     = regexp.MustCompile(`\[([^\[\]]*)\]`)
	reRadeonT     = regexp.MustCompile(`\bRadeonT\b`)
	reVendor      = regexp.MustCompile(`(?i)^(?:nvidia corporation|nvidia|advanced micro devices, inc\.|amd/ati|amd|ati|intel corporation|intel|mesa)\s+`)
	reNoise       = regexp.MustCompile(`(?i)\b(?:compute engine|series|direct3d\d+.*|vs_\d.*|opengl.*|unspecified version|/pcie/sse2|\(radeonsi.*|/sse2)\b.*$`)
	rePCIeTail    = regexp.MustCompile(`(?i)/pcie.*$`)
	reGB          = regexp.MustCompile(`(?i)\b(\d+)\s*gb\b`)
	reParenGB     = regexp.MustCompile(`\((\d+GB)\)`)
	reRXGlue      = regexp.MustCompile(`(?i)\brx(\d)`)
	reVegaGlue    = regexp.MustCompile(`(?i)\bvega(\d)`)
	reRXVegaIGP   = regexp.MustCompile(`(?i)\brx vega (3|6|7|8|9|10|11)\b`)
	reLaptopGPU   = regexp.MustCompile(`(?i)\blaptop gpu\b`)
	reMobileMaxQ  = regexp.MustCompile(`(?i)\s+(?:mobile\s*/\s*max-q|max-q\s*/\s*mobile).*$`)
	reMobileTail  = regexp.MustCompile(`(?i)\s+mobile$`)
	reArcGPU      = regexp.MustCompile(`(?i)^(arc .*?)\s+(?:gpu|graphics)\b(.*)$`)
	reHasDigit    = regexp.MustCompile(`\d`)
	reGraphicsEnd = regexp.MustCompile(`(?i)\s+graphics$`)
	reMesaChip    = regexp.MustCompile(`(?i)\s*\((?:adl|tgl|rkl|dg\d|rpl|mtl|icl|kbl|cfl|cml|whl|skl|bdw|hsw|glk|apl|jsl|ehl|lnl|bmg|arl|ptl|wcl)[^)]*\)`)
	reRadeonsi    = regexp.MustCompile(`(?i)\s*\((?:radeonsi|radv|navi|renoir|raphael|cezanne|phoenix|rembrandt|vega|raven|picasso|lucienne)[^)]*\)`)
)

// GPUName возвращает каноническое имя видеоядра.
func GPUName(raw string) string {
	x := strings.ReplaceAll(raw, "\u00a0", " ")
	x = unwrapANGLE(x)
	x = reZluda.ReplaceAllString(x, "")
	x = reHexTag.ReplaceAllString(x, "")
	x = reMarks.ReplaceAllString(x, "")
	// «Navi 21 [Radeon RX 6800 XT]», «GA104 [GeForce RTX 3070]» — в базе PCI
	// торговое имя стоит в последних скобках.
	if m := reBracket.FindAllStringSubmatch(x, -1); len(m) > 0 {
		if s := strings.TrimSpace(m[len(m)-1][1]); looksLikeGPU(s) {
			x = s
		}
	}
	x = reRadeonT.ReplaceAllString(x, "Radeon")
	x = strings.TrimSpace(x)
	for {
		y := reVendor.ReplaceAllString(x, "")
		if y == x || y == "" {
			break
		}
		x = strings.TrimSpace(y)
	}
	x = reMesaChip.ReplaceAllString(x, "")
	x = reRadeonsi.ReplaceAllString(x, "")
	x = rePCIeTail.ReplaceAllString(x, "")
	x = reNoise.ReplaceAllString(x, "")
	x = reDisplayTail.ReplaceAllString(x, "")
	x = reGB.ReplaceAllString(x, "${1}GB")
	x = reParenGB.ReplaceAllString(x, "$1")
	x = reRXGlue.ReplaceAllString(x, "RX $1")
	x = reVegaGlue.ReplaceAllString(x, "Vega $1")
	x = reRXVegaIGP.ReplaceAllString(x, "Vega $1")
	x = reLaptopGPU.ReplaceAllString(x, "Laptop")
	x = reMobileMaxQ.ReplaceAllString(x, " Laptop")
	x = strings.TrimSpace(x)
	x = reMobileTail.ReplaceAllStringFunc(x, func(string) string {
		if strings.HasPrefix(strings.ToLower(x), "geforce rtx") {
			return " Laptop"
		}
		return ""
	})
	if m := reArcGPU.FindStringSubmatch(x); m != nil && reHasDigit.MatchString(m[1]) {
		x = m[1] + m[2]
	}
	if reHasDigit.MatchString(x) {
		x = reGraphicsEnd.ReplaceAllString(x, "")
	}
	return strings.TrimSpace(reSpaces.ReplaceAllString(x, " "))
}

// unwrapANGLE достаёт имя видеокарты из строки WebGL-рендерера вида
// «ANGLE (Intel, Mesa Intel(R) Iris(R) Xe Graphics (ADL GT2), OpenGL 4.6)».
func unwrapANGLE(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "ANGLE (") || !strings.HasSuffix(t, ")") {
		return s
	}
	t = strings.TrimSuffix(strings.TrimPrefix(t, "ANGLE ("), ")")
	parts := splitTop(t)
	if len(parts) >= 2 {
		t = parts[1]
	} else {
		t = parts[0]
	}
	if _, after, ok := strings.Cut(t, "ANGLE Metal Renderer:"); ok {
		t = after
	}
	return strings.TrimSpace(t)
}

// splitTop делит строку по запятым верхнего уровня, не заходя в скобки.
func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

var reGPUBrand = regexp.MustCompile(`(?i)geforce|quadro|radeon|tesla|firepro|titan|iris|uhd graphics|hd graphics|arc |rtx|gtx|nvs|instinct`)

func looksLikeGPU(s string) bool { return reGPUBrand.MatchString(s) }

// GPUCandidates раскрывает сводные записи базы PCI, где один идентификатор
// соответствует нескольким моделям: «Radeon RX 6700/6700 XT / 6800M».
func GPUCandidates(name string) []string {
	if !strings.Contains(name, "/") {
		return []string{name}
	}
	parts := strings.Split(name, "/")
	first := strings.TrimSpace(parts[0])
	i := strings.LastIndex(first, " ")
	prefix := ""
	for ; i > 0; i = strings.LastIndex(first[:i], " ") {
		// Общая часть — всё до первого слова с цифрой.
		if !reHasDigit.MatchString(first[:i]) {
			prefix = first[:i+1]
			break
		}
	}
	out := []string{first}
	for _, p := range parts[1:] {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if prefix != "" && reHasDigit.MatchString(p) && !looksLikeGPU(p) {
			p = prefix + p
		}
		out = append(out, p)
	}
	return out
}

// GenericGPU сообщает, что имя не определяет конкретное видеоядро: драйвер
// AMD называет «Radeon Graphics» десятки разных встроенных ядер. Такие ядра
// различаются по процессору, в который они встроены.
func GenericGPU(name string) bool {
	switch strings.ToLower(name) {
	case "radeon graphics", "radeon pro graphics", "radeon tm graphics", "radeon", "radeon rx graphics",
		"graphics", "arc graphics", "arc pro graphics", "arc", "arc pro", "uhd graphics", "hd graphics":
		return true
	}
	return false
}

func key(name string) string { return strings.ToLower(name) }

// CoupledGPUKey — ключ встроенного видеоядра с общим именем: ядро плюс
// процессор.
func CoupledGPUKey(gpu, cpu string) string { return key(gpu) + " @ " + key(cpu) }
