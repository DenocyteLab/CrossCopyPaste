package site

// The guides (/guides): docs/*.md, shown as pages. go:embed can't reach
// outside the module, so guides/ holds copies; a test checks they're the same.
//
//go:generate cp ../../../docs/android.md ../../../docs/ios.md ../../../docs/mac.md ../../../docs/windows.md ../../../docs/linux.md ../../../docs/server.md ../../../docs/protocol.md guides/

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
)

//go:embed guides/*.md
var guideFiles embed.FS

// Guide is one of the guides.
type Guide struct {
	Slug, Title, About, Icon string
	file                     string

	Body     template.HTML
	Sections []GuideSection // its headings, for "On this page"
}

type GuideSection struct {
	ID, Title string
}

// guideList is every guide, in the order they're shown.
var guideList = []Guide{
	{Slug: "android", file: "android", Icon: "phone", Title: "Android", About: "Install the app, send and receive from anywhere on your phone."},
	{Slug: "iphone", file: "ios", Icon: "phone", Title: "iPhone and iPad", About: "Control Center, the Action button, Back Tap and the share sheet."},
	{Slug: "mac", file: "mac", Icon: "laptop", Title: "Mac", About: "The menu bar, and shortcuts that work in any app."},
	{Slug: "windows", file: "windows", Icon: "monitor", Title: "Windows", About: "The tray, hotkeys, and sending what you’ve selected."},
	{Slug: "linux", file: "linux", Icon: "terminal", Title: "Linux and the terminal", About: "Install ccopy, sign in, and use it over SSH."},
	{Slug: "self-host", file: "server", Icon: "server", Title: "Host it yourself", About: "Run it on Docker, Unraid, Synology or Portainer."},
	{Slug: "encryption", file: "protocol", Icon: "lock", Title: "How the encryption works", About: "What’s encrypted, with which keys, and what nobody else can see."},
}

var (
	// Only for people with the code.
	buildSection = regexp.MustCompile(`(?ms)^## (?:Build from source|Development)\n.*?(^## |\z)`)
	// Pictures aren't on the site.
	pictures = regexp.MustCompile(`(?ms)^<p align="center">.*?</p>\n`)
	title    = regexp.MustCompile(`\A# .*\n`)
)

// loadGuides turns the guides into HTML. sourceURL is where the code is, for
// links to files that aren't guides.
func loadGuides(sourceURL string) ([]Guide, error) {
	md := goldmark.New(
		goldmark.WithExtensions(extension.Table),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
		goldmark.WithRendererOptions(html.WithUnsafe()), // <details> and <kbd>: the guides are our own
	)
	slugs := map[string]string{}
	for _, g := range guideList {
		slugs[g.file+".md"] = g.Slug
	}
	out := make([]Guide, 0, len(guideList))
	for _, g := range guideList {
		src, err := guideFiles.ReadFile("guides/" + g.file + ".md")
		if err != nil {
			return nil, err
		}
		src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
		src = title.ReplaceAll(src, nil)
		src = buildSection.ReplaceAll(src, []byte("$1"))
		src = pictures.ReplaceAll(src, nil)
		doc := md.Parser().Parse(text.NewReader(src))
		err = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			switch n := n.(type) {
			case *ast.Link:
				n.Destination = []byte(guideLink(string(n.Destination), slugs, sourceURL))
			case *ast.Heading:
				if id, ok := n.AttributeString("id"); ok && n.Level == 2 {
					g.Sections = append(g.Sections, GuideSection{string(id.([]byte)), headingText(n, src)})
				}
			}
			return ast.WalkContinue, nil
		})
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := md.Renderer().Render(&buf, src, doc); err != nil {
			return nil, fmt.Errorf("the %s guide: %w", g.Slug, err)
		}
		// Wide tables scroll by themselves, not the page.
		body := strings.NewReplacer("<table>", `<div class="table"><table>`, "</table>", "</table></div>").Replace(buf.String())
		g.Body = template.HTML(body)
		out = append(out, g)
	}
	return out, nil
}

// guideLink is where a link in a guide leads on the site.
func guideLink(to string, slugs map[string]string, sourceURL string) string {
	if strings.HasPrefix(to, sourceURL+"/releases/latest") && !strings.Contains(to, "/download/") {
		return "/download"
	}
	if strings.Contains(to, "://") || strings.HasPrefix(to, "#") || strings.HasPrefix(to, "mailto:") {
		return to
	}
	file, fragment, _ := strings.Cut(to, "#")
	if slug, ok := slugs[file]; ok {
		if fragment != "" {
			fragment = "#" + fragment
		}
		return "/guides/" + slug + fragment
	}
	if path, ok := strings.CutPrefix(file, "../"); ok {
		return sourceURL + "/blob/master/" + path
	}
	return sourceURL + "/blob/master/docs/" + file
}

// headingText is a heading's words, without its formatting.
func headingText(n ast.Node, src []byte) string {
	var b strings.Builder
	ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if t, ok := c.(*ast.Text); ok && entering {
			b.Write(t.Segment.Value(src))
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}
