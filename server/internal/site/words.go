package site

import (
	"fmt"
	"strconv"
	"time"
)

// DescribeClipSize says how much text a plan's clip size holds, in words
// people understand rather than bytes: "about 2,500 words (around 5
// pages)". The figures are always round, and rounded down, so the page never
// promises more than fits: an average English word with its space is about 6
// bytes, and a page about 500 words.
func DescribeClipSize(bytes int64) string {
	words := roundDown(float64(bytes) / 6)
	pages := roundDown(float64(words) / 500)
	var size string
	switch {
	case pages >= 600:
		size = "several novels"
	case pages >= 250:
		size = "a whole novel"
	case pages == 1:
		size = "around 1 page"
	case pages > 1:
		size = "around " + thousands(pages) + " pages"
	default:
		size = "a few paragraphs"
	}
	return fmt.Sprintf("about %s words (%s)", thousands(words), size)
}

// roundDown is the largest round figure (1, 1.5, 2, 2.5, 3, 4, 5, 6, 7.5 or
// 8 times a power of ten) that isn't more than n.
func roundDown(n float64) int64 {
	if n < 1 {
		return 0
	}
	mag := int64(1)
	for float64(mag*10) <= n {
		mag *= 10
	}
	best := int64(0)
	for _, f := range []float64{1, 1.5, 2, 2.5, 3, 4, 5, 6, 7.5, 8} {
		if v := int64(f * float64(mag)); float64(v) <= n && v > best {
			best = v
		}
	}
	return best
}

// thousands writes 150000 as "150,000".
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// DescribeWait says how long a clip waits, in words: "10 minutes", "1 hour",
// "90 seconds". Without a time set, it's the default, 10 minutes.
func DescribeWait(d time.Duration) string {
	if d <= 0 {
		d = 10 * time.Minute
	}
	n, unit := int64(d/time.Second), "second"
	switch {
	case d%time.Hour == 0:
		n, unit = int64(d/time.Hour), "hour"
	case d%time.Minute == 0:
		n, unit = int64(d/time.Minute), "minute"
	}
	if n == 1 {
		return "1 " + unit
	}
	return strconv.FormatInt(n, 10) + " " + unit + "s"
}
