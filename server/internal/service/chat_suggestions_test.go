package service

import (
	"slices"
	"strings"
	"testing"
)

func TestSplitChatFollowUps(t *testing.T) {
	const start, end = "<baton-followups>", "</baton-followups>"
	longQuestion := strings.Repeat("问", 199) + "🧪"
	tests := []struct {
		name      string
		body      string
		clean     string
		followUps []string
	}{
		{"Chinese", "见下文。\n\n" + start + "\n怎么验证？\n可以回滚吗？\n" + end + "\n\t", "见下文。", []string{"怎么验证？", "可以回滚吗？"}},
		{"English", "Try a smaller batch.\n" + start + "\r\nHow small?\r\n" + end, "Try a smaller batch.", []string{"How small?"}},
		{"no tags", "Unchanged reply.  \n", "Unchanged reply.  \n", nil},
		{"middle block", "Use " + start + "example" + end + " at the end. \n", "Use " + start + "example" + end + " at the end. \n", nil},
		{"middle and final blocks", "Keep " + start + "example" + end + " here.\n" + start + "\nWhat else?\n" + end, "Keep " + start + "example" + end + " here.", []string{"What else?"}},
		{"missing end tag", "Partial reply. \n" + start + "\nHow can I", "Partial reply.", nil},
		{"more than three", "Reply\n" + start + "\nFirst?\nSecond?\nThird?\nFourth?\n" + end, "Reply", []string{"First?", "Second?", "Third?"}},
		{"empty and duplicate entries", "Reply\n" + start + "\n\n  How? \n- \n* How?\nWhy?\n Why? \n" + end, "Reply", []string{"How?", "Why?"}},
		{"only empty entries", "Reply\n" + start + "\n  \n- \n1. \n" + end, "Reply", nil},
		{"list prefixes", "Reply\n" + start + "\n - Why?\n* How?\n12. When?\n" + end, "Reply", []string{"Why?", "How?", "When?"}},
		{"parenthesized prefix", "Reply\n" + start + "\n1) How?\n2)Why?\n1.5 GB?\n" + end, "Reply", []string{"How?", "Why?", "1.5 GB?"}},
		{"rune limit and duplicates after truncation", "Reply\n" + start + "\n" + longQuestion + "甲\n" + longQuestion + "乙\nAnything else?\n" + end, "Reply", []string{longQuestion, "Anything else?"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clean, followUps := splitChatFollowUps(tt.body)
			if clean != tt.clean || !slices.Equal(followUps, tt.followUps) {
				t.Fatalf("splitChatFollowUps = %q, %q, want %q, %q", clean, followUps, tt.clean, tt.followUps)
			}
		})
	}
}
