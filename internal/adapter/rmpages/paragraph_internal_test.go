// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

//go:build cgo

package rmpages

import (
	"testing"

	"github.com/altessa-s/rmlines-go"

	"github.com/altessa-s/rmctl/internal/domain"
)

// TestParagraphLevelAndTick pins how a paragraph's style, nesting level and checkbox tick are
// decoded from the format's raw style and its tag 3 value, including no format and unknown styles.
func TestParagraphLevelAndTick(t *testing.T) {
	t.Parallel()

	third := func(v uint32) *uint32 { return &v }

	cases := []struct {
		name   string
		format *rmlines.ParagraphFormat
		want   domain.Paragraph
	}{
		{"no format", nil, domain.Paragraph{Style: domain.StylePlain}},
		{"unknown style", &rmlines.ParagraphFormat{Raw: 200}, domain.Paragraph{Style: domain.StylePlain}},
		{"heading keeps no level", &rmlines.ParagraphFormat{Raw: 2, Third: third(0x02)}, domain.Paragraph{Style: domain.StyleHeading}},
		{"bullet", &rmlines.ParagraphFormat{Raw: 4}, domain.Paragraph{Style: domain.StyleBullet}},
		{"rM2 nested bullet", &rmlines.ParagraphFormat{Raw: 5}, domain.Paragraph{Style: domain.StyleBulletNested}},
		// A nested style whose tag 3 names the first level keeps the style's
		// own depth, the second.
		{"nested bullet at level 1", &rmlines.ParagraphFormat{Raw: 5, Third: third(0x00)}, domain.Paragraph{Style: domain.StyleBulletNested}},
		// The levels the Paper Pro Move writes into tag 3.
		{"bullet level 2", &rmlines.ParagraphFormat{Raw: 5, Third: third(0x01)}, domain.Paragraph{Style: domain.StyleBulletNested, Level: 2}},
		{"bullet level 3", &rmlines.ParagraphFormat{Raw: 5, Third: third(0x02)}, domain.Paragraph{Style: domain.StyleBulletNested, Level: 3}},
		{"numbered level 3", &rmlines.ParagraphFormat{Raw: 11, Third: third(0x22)}, domain.Paragraph{Style: domain.StyleNumberedNested, Level: 3}},
		{"checkbox level 2", &rmlines.ParagraphFormat{Raw: 8, Third: third(0x11)}, domain.Paragraph{Style: domain.StyleCheckboxNested, Level: 2}},
		{"checked nested", &rmlines.ParagraphFormat{Raw: 9, Third: third(0x12)}, domain.Paragraph{Style: domain.StyleCheckboxDoneNested, Level: 3}},
		// A checkbox ticked by the bit beside its style.
		{"ticked by bit", &rmlines.ParagraphFormat{Raw: 6, Third: third(0x100)}, domain.Paragraph{Style: domain.StyleCheckboxDone}},
		{"nested ticked by bit", &rmlines.ParagraphFormat{Raw: 8, Third: third(0x111)}, domain.Paragraph{Style: domain.StyleCheckboxDoneNested, Level: 2}},
	}
	for _, c := range cases {
		if got := paragraph(rmlines.Paragraph{Format: c.format}); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
