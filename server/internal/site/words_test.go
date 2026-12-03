package site

import "testing"

func TestDescribeClipSize(t *testing.T) {
	for kb, want := range map[int64]string{
		4:     "about 600 words (around 1 page)",
		8:     "about 1,000 words (around 2 pages)",
		16:    "about 2,500 words (around 5 pages)",
		32:    "about 5,000 words (around 10 pages)",
		64:    "about 10,000 words (around 20 pages)",
		512:   "about 80,000 words (around 150 pages)",
		1024:  "about 150,000 words (a whole novel)",
		2048:  "about 300,000 words (several novels)",
		16384: "about 2,500,000 words (several novels)",
	} {
		if got := DescribeClipSize(kb * 1024); got != want {
			t.Errorf("%d KB: %q, want %q", kb, got, want)
		}
	}
	if got := DescribeClipSize(500); got != "about 80 words (a few paragraphs)" {
		t.Errorf("500 bytes: %q", got)
	}
}

func TestRoundDown(t *testing.T) {
	for n, want := range map[float64]int64{0.5: 0, 1: 1, 1.4: 1, 9.9: 8, 10: 10, 2730.6: 2500, 174762: 150000, 1000000: 1000000} {
		if got := roundDown(n); got != want {
			t.Errorf("roundDown(%v) = %d, want %d", n, got, want)
		}
	}
}
