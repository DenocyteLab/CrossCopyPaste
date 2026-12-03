package site

// The Android app uses the same passkeys as this site (docs/protocol.md,
// Passkeys). Android lets it ask for them because the site says it's ours, at
// /.well-known/assetlinks.json; the server then accepts the passkeys' answers
// from the app's own origin.

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
)

const androidPackage = "com.crosscopypaste"

// androidCerts are the SHA-256 fingerprints of the certificates the app is
// signed with. They're public: every copy of the app carries its certificate.
var androidCerts = []string{
	// The releases on GitHub.
	"ED:5B:8C:2E:2F:99:ED:8E:15:CF:60:E5:0C:0B:38:6E:55:3F:D5:01:0B:0D:71:D0:DD:BE:AE:E4:8F:33:EA:08",
	// Google Play's own. The one its Digital Asset Links snippet names (its page
	// lists it as the previous key; Android 16 and lower, says its help), then the
	// new pair: the classical key, and the post-quantum one.
	"1C:08:EB:3D:87:5D:7C:E1:EF:4F:B5:DE:EA:D4:24:1B:79:7C:C0:3F:55:5B:F7:5B:32:6D:EF:C7:FE:A9:2C:86",
	"F7:63:39:45:85:31:E5:D6:34:F1:C8:8D:D2:31:0F:D2:98:AF:28:AF:BF:EA:40:75:2F:EC:D0:81:49:1F:E8:B2",
	"D5:43:55:27:B7:00:A9:F7:5E:CC:BC:A3:99:0C:6E:44:02:26:36:05:E7:8E:BE:7B:63:29:7D:94:24:DF:D3:E0",
}

// assetLinks is /.well-known/assetlinks.json.
var assetLinks = func() []byte {
	b, err := json.Marshal([]any{map[string]any{
		"relation": []string{"delegate_permission/common.handle_all_urls", "delegate_permission/common.get_login_creds"},
		"target": map[string]any{
			"namespace":                "android_app",
			"package_name":             androidPackage,
			"sha256_cert_fingerprints": androidCerts,
		},
	}})
	if err != nil {
		panic(err)
	}
	return b
}()

// AndroidOrigins are what passkeys' answers from the Android app give as
// their origin, where a website's give its address.
func AndroidOrigins() []string {
	var out []string
	for _, c := range androidCerts {
		b, err := hex.DecodeString(strings.ReplaceAll(c, ":", ""))
		if err != nil || len(b) != sha256.Size {
			panic("site: not a SHA-256 fingerprint: " + c)
		}
		out = append(out, "android:apk-key-hash:"+base64.RawURLEncoding.EncodeToString(b))
	}
	return out
}
