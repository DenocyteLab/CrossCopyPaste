// Package useragent names browsers and systems from a User-Agent header, for
// lists people read: "Chrome on Windows", "Passkey on iPhone".
package useragent

import (
	"strings"
)

// Browser names the browser in a User-Agent, like "Chrome on Windows".
func Browser(ua string) string {
	name := "A browser"
	for _, b := range [][2]string{{"Edg", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser/", "Samsung Internet"}, {"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"}, {"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, b[0]) {
			name = b[1]
			break
		}
	}
	if s := System(ua); s != "" {
		return name + " on " + s
	}
	return name
}

// System names the operating system in a browser's User-Agent.
func System(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"):
		return "iPhone"
	case strings.Contains(ua, "iPad"):
		return "iPad"
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "CrOS"):
		return "ChromeOS"
	case strings.Contains(ua, "Windows"):
		return "Windows"
	case strings.Contains(ua, "Macintosh"):
		return "Mac"
	case strings.Contains(ua, "Linux"):
		return "Linux"
	}
	return ""
}
