// Package links removes links a model wrote that do not appear in the text it was given.
package links

import (
	"regexp"
	"strings"
)

// A bare IPv4 address counts as a link only with a port or a path, so a version such as 1.2.3.4 stays.
var pattern = regexp.MustCompile(`(?i)https?://[^\s<>"')\]]+|\b(?:[a-z0-9-]+\.)+([a-z]{2,})\b(?::\d+)?(?:/[^\s<>"')\]]*)?|\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+(?:/[^\s<>"')\]]*)?|/[^\s<>"')\]]*)`)

// countryDomains are the two-letter top-level domains in use. Any other two-letter ending ("EE.UU.", "p.ej.",
// "Node.js") is ordinary text, while every longer one counts as a domain so that new ones are never missed.
var countryDomains = func() map[string]bool {
	set := map[string]bool{}
	for _, d := range strings.Fields(`ac ad ae af ag ai al am ao aq ar as at au aw ax az ba bb bd be bf bg bh bi bj bm bn bo br bs bt bw by bz
		ca cc cd cf cg ch ci ck cl cm cn co cr cu cv cw cx cy cz de dj dk dm do dz ec ee eg er es et eu fi fj fk fm fo fr
		ga gd ge gf gg gh gi gl gm gn gp gq gr gs gt gu gw gy hk hm hn hr ht hu id ie il im in io iq ir is it je jm jo jp
		ke kg kh ki km kn kp kr kw ky kz la lb lc li lk lr ls lt lu lv ly ma mc md me mg mh mk ml mm mn mo mp mq mr ms mt
		mu mv mw mx my mz na nc ne nf ng ni nl no np nr nu nz om pa pe pf pg ph pk pl pm pn pr ps pt pw py qa re ro rs ru
		rw sa sb sc sd se sg sh si sk sl sm sn so sr ss st su sv sx sy sz tc td tf tg th tj tk tl tm tn to tr tt tv tw tz
		ua ug uk us uy uz va vc ve vg vi vn vu wf ws ye yt za zm zw`) {
		set[d] = true
	}
	return set
}()

// Keep replaces each link in text, with or without a scheme, that does not appear in any of sources.
func Keep(text string, sources []string) string {
	seen := make([]string, len(sources))
	for i, s := range sources {
		seen[i] = strings.ToLower(s)
	}
	return pattern.ReplaceAllStringFunc(text, func(match string) string {
		link := strings.TrimRight(match, ".,;:!?")
		if parts := pattern.FindStringSubmatch(link); parts != nil && len(parts[1]) == 2 && !countryDomains[strings.ToLower(parts[1])] {
			return match
		}
		for _, s := range seen {
			if strings.Contains(s, strings.ToLower(link)) {
				return match
			}
		}
		return "[link removed]" + match[len(link):]
	})
}
