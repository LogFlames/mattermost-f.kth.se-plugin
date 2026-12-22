package digestformat

import (
	"fmt"
	"strings"
	"testing"
)

func TestSplitDigestPreservesItemsAndSectionHeadings(t *testing.T) {
	message := "### Digest\n\n#### Recent posts\n\n- " + strings.Repeat("a", 30) +
		"\n- " + strings.Repeat("b", 30) + "\n\n#### Current information\n\n- " + strings.Repeat("c", 30)
	parts, err := Split(message, 70)
	if err != nil || len(parts) != 3 {
		t.Fatalf("parts=%q error=%v", parts, err)
	}
	if !strings.HasPrefix(parts[0], "### Digest\n\n#### Recent posts") {
		t.Errorf("first part should retain its title and section heading: %s", parts[0])
	}
	for index, part := range parts[1:] {
		if strings.Contains(part, "###") || strings.Contains(part, "####") || strings.Contains(part, "#####") {
			t.Errorf("continuation part %d should not repeat headings: %s", index+1, part)
		}
	}
	if _, err := Split(fmt.Sprintf("### Digest\n#### Recent posts\n- %s", strings.Repeat("a", 100)), 70); err == nil {
		t.Fatal("oversized item should not be truncated")
	}
}

func TestSplitDigestEmitsSectionHeadingOncePerPost(t *testing.T) {
	message := "### Digest\n\n#### Recent posts\n\n##### Studies\n\n- a\n\n##### Events\n\n- b\n- c"
	parts, err := Split(message, 1000)
	if err != nil || len(parts) != 1 || strings.Count(parts[0], "#### Recent posts") != 1 ||
		!strings.Contains(parts[0], "##### Studies") || !strings.Contains(parts[0], "##### Events") {
		t.Fatalf("parts=%q error=%v", parts, err)
	}
}

func TestSplitDigestRepeatsOnlySubsectionHeadingInContinuationParts(t *testing.T) {
	message := "### Digest\n\n#### Recent posts\n\n##### Studies\n\n- " + strings.Repeat("a", 30) +
		"\n- " + strings.Repeat("b", 30) + "\n\n#### Recent posts\n\n##### Events\n\n- " + strings.Repeat("c", 30)
	parts, err := Split(message, 90)
	if err != nil || len(parts) != 3 {
		t.Fatalf("parts=%q error=%v", parts, err)
	}
	if !strings.Contains(parts[0], "### Digest") || !strings.Contains(parts[0], "#### Recent posts") ||
		!strings.Contains(parts[0], "##### Studies") {
		t.Errorf("first part is missing its headings: %s", parts[0])
	}
	if !strings.HasPrefix(parts[1], "##### Studies\n- ") ||
		!strings.HasPrefix(parts[2], "##### Events\n- ") {
		t.Errorf("continuation parts should retain only their subsection heading: %q", parts)
	}
	for _, part := range parts[1:] {
		if strings.Contains(part, "### Digest") || strings.Contains(part, "#### Recent posts") {
			t.Errorf("continuation part repeated a title or section heading: %s", part)
		}
	}
}

func TestSplitDigestPreservesWarningOnlyInFirstPart(t *testing.T) {
	warning := "*AI-summarized information may be incorrect or outdated.*"
	message := "### Digest\n" + warning + "\n\n#### Recent posts\n\n- " + strings.Repeat("a", 30) +
		"\n- " + strings.Repeat("b", 30)
	parts, err := Split(message, 130)
	if err != nil || len(parts) != 2 {
		t.Fatalf("parts=%q error=%v", parts, err)
	}
	if !strings.HasPrefix(parts[0], "### Digest\n"+warning+"\n") {
		t.Errorf("first part is missing title or warning: %q", parts[0])
	}
	if strings.Contains(parts[1], "### Digest") || strings.Contains(parts[1], warning) {
		t.Errorf("continuation part repeated title or warning: %q", parts[1])
	}
}
