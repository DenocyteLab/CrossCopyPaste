package passkey

import (
	"encoding/hex"
	"strings"
)

// providers name the common places passkeys are kept, by the AAGUID their
// authenticators report (from the community list at
// github.com/passkeydeveloper/passkey-authenticator-aaguids).
var providers = map[string]string{
	"ea9b8d66-4d01-1d21-3ce4-b6b48cb575d4": "Google Password Manager",
	"adce0002-35bc-c60a-648b-0b25f1f05503": "Chrome on Mac",
	"b5397666-4885-aa6b-cebf-e52262a439a2": "Chromium",
	"771b48fd-d3d4-4f74-9232-fc157ab0507a": "Edge on Mac",
	"08987058-cadc-4b81-b6e1-30de50dcbe96": "Windows Hello",
	"9ddd1817-af5a-4672-a2b9-3e3dd95000a9": "Windows Hello",
	"6028b017-b1d4-4c02-b4b3-afcdafc96bb2": "Windows Hello",
	"d3452668-01fd-4c12-926c-83a4204853aa": "Microsoft Password Manager",
	"fbfc3007-154e-4ecc-8c0b-6e020557d7bd": "iCloud Keychain",
	"dd4ec289-e01d-41c9-bb89-70fa845d4bf2": "iCloud Keychain",
	"53414d53-554e-4700-0000-000000000000": "Samsung Pass",
	"bada5566-a7aa-401f-bd96-45619a55120d": "1Password",
	"d548826e-79b4-db40-a3d8-11116f7e8349": "Bitwarden",
	"531126d6-e717-415c-9320-3d9aa6981239": "Dashlane",
	"b84e4048-15dc-4dd0-8640-f4f60813c8af": "NordPass",
	"0ea242b4-43c4-4a1b-8b17-dd6d0b6baec6": "Keeper",
	"f3809540-7f14-49c1-a8b3-8f813b225541": "Enpass",
	"50726f74-6f6e-5061-7373-50726f746f6e": "Proton Pass",
	"fdb141b2-5d84-443e-8a35-4698c205a502": "KeePassXC",
	"eaecdef2-1c31-5634-8639-f1cbd9c00a08": "KeePassDX",
	"b78a0a55-6ef8-d246-a042-ba0f6d55050c": "LastPass",
	"b35a26b2-8f6e-4697-ab1d-d44db4da28c6": "Zoho Vault",
}

// Name is what to call a new passkey in the account's list: where it's kept
// if the authenticator says, otherwise a security key (bound to one device)
// or a passkey on the system that made it.
func Name(c Credential, userAgent string) string {
	if len(c.AAGUID) == 16 {
		h := hex.EncodeToString(c.AAGUID)
		if n, ok := providers[h[0:8]+"-"+h[8:12]+"-"+h[12:16]+"-"+h[16:20]+"-"+h[20:]]; ok {
			return n
		}
	}
	if !c.Backup && c.Attachment == "cross-platform" {
		return "Security key"
	}
	if s := system(userAgent); s != "" {
		return "Passkey on " + s
	}
	return "Passkey"
}

// Browser names the browser in a User-Agent, like "Chrome on Windows".
func Browser(ua string) string {
	name := "A browser"
	for _, b := range [][2]string{{"Edg", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser/", "Samsung Internet"}, {"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"}, {"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, b[0]) {
			name = b[1]
			break
		}
	}
	if s := system(ua); s != "" {
		return name + " on " + s
	}
	return name
}

// system names the operating system in a browser's User-Agent.
func system(ua string) string {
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
