package assess

import (
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
)

// gapOf returns the coverage gap with this code.
func gapOf(c Coverage, code string) (Gap, bool) {
	for _, g := range c.Gaps {
		if g.Code == code {
			return g, true
		}
	}
	return Gap{}, false
}

// THE HOLE THIS CLOSES. Recognition for the data-loss caveat worked on the
// provider prefix, so a type from a curated provider that is not on the list
// was ranked on its action alone and nothing said the data question had gone
// unasked. Destroying aws_review_probe read exactly like destroying a type the
// list had been checked against and found harmless.
func TestUnlistedTypeFromKnownProviderIsNamedInCoverage(t *testing.T) {
	r := Assess(planOf(change("aws_review_probe.a", "aws_review_probe", tfjson.ActionDelete)))

	g, ok := gapOf(r.Coverage, GapDataLossUnassessed)
	if !ok {
		t.Fatalf("no %s gap: %+v", GapDataLossUnassessed, r.Coverage.Gaps)
	}
	if g.Count != 1 || g.Of != 1 {
		t.Errorf("Count/Of = %d/%d, want 1/1", g.Count, g.Of)
	}

	// The finding itself stays as it was. The caveat is said once per report,
	// not welded onto a destroy that is probably harmless - see the issue.
	for _, a := range r.Findings[0].Annotations {
		if a.Code == AnnUnknownVendor {
			t.Error("aws is a curated provider: the per-finding caveat must not fire")
		}
	}
}

// A type the list carries has had the question asked and answered, so it is in
// the denominator and not in the count.
func TestListedTypeIsNotCountedAsUnassessed(t *testing.T) {
	r := Assess(planOf(
		change("aws_db_instance.main", "aws_db_instance", tfjson.ActionDelete),
		change("aws_review_probe.a", "aws_review_probe", tfjson.ActionDelete),
	))

	g, ok := gapOf(r.Coverage, GapDataLossUnassessed)
	if !ok {
		t.Fatalf("no %s gap: %+v", GapDataLossUnassessed, r.Coverage.Gaps)
	}
	if g.Count != 1 || g.Of != 2 {
		t.Errorf("Count/Of = %d/%d, want 1/2", g.Count, g.Of)
	}
}

// Every destroyed type is on the list, so there is no silence to report. A gap
// that fired here would be saying the question was not asked when it was.
func TestAllListedTypesRaiseNoGap(t *testing.T) {
	r := Assess(planOf(
		change("aws_db_instance.main", "aws_db_instance", tfjson.ActionDelete),
		change("aws_s3_bucket.b", "aws_s3_bucket", tfjson.ActionDelete),
	))
	if g, ok := gapOf(r.Coverage, GapDataLossUnassessed); ok {
		t.Errorf("gap fired with every type on the list: %+v", g)
	}
}

// Nothing is destroyed, so the question never arises.
func TestNoDestroyRaisesNoGap(t *testing.T) {
	r := Assess(planOf(
		change("aws_review_probe.a", "aws_review_probe", tfjson.ActionCreate),
		change("aws_review_probe.b", "aws_review_probe", tfjson.ActionUpdate),
	))
	if g, ok := gapOf(r.Coverage, GapDataLossUnassessed); ok {
		t.Errorf("gap fired with nothing destroyed: %+v", g)
	}
}

// A replacement destroys the existing object, whichever way round it runs, so
// it asks the same question a delete does.
func TestReplacementCountsBothWaysRound(t *testing.T) {
	for _, tc := range []struct {
		name    string
		actions []tfjson.Action
	}{
		{"destroy first", []tfjson.Action{tfjson.ActionDelete, tfjson.ActionCreate}},
		{"create first", []tfjson.Action{tfjson.ActionCreate, tfjson.ActionDelete}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Assess(planOf(change("aws_review_probe.a", "aws_review_probe", tc.actions...)))
			g, ok := gapOf(r.Coverage, GapDataLossUnassessed)
			if !ok {
				t.Fatalf("no %s gap: %+v", GapDataLossUnassessed, r.Coverage.Gaps)
			}
			if g.Count != 1 || g.Of != 1 {
				t.Errorf("Count/Of = %d/%d, want 1/1", g.Count, g.Of)
			}
		})
	}
}

// THE DENOMINATOR IS TYPES, NOT CHANGES. Fifty copies of one type is one
// unanswered question, and counting it fifty times would make the number
// describe the size of the plan rather than the size of the silence.
func TestTypesAreCountedOnceEachHoweverManyCopies(t *testing.T) {
	r := Assess(planOf(
		change("aws_review_probe.a", "aws_review_probe", tfjson.ActionDelete),
		change("aws_review_probe.b", "aws_review_probe", tfjson.ActionDelete),
		change("aws_review_probe.c", "aws_review_probe", tfjson.ActionDelete),
	))
	g, _ := gapOf(r.Coverage, GapDataLossUnassessed)
	if g.Count != 1 || g.Of != 1 {
		t.Errorf("Count/Of = %d/%d, want 1/1 - three copies of one type", g.Count, g.Of)
	}
}

// An operation this build cannot read says nothing about whether it destroys
// anything, so it cannot join either side of this count. It has its own gap.
func TestUnreadableOperationIsNotCounted(t *testing.T) {
	rc := change("aws_review_probe.a", "aws_review_probe")
	rc.Change.Actions = tfjson.Actions{tfjson.Action("teleport")}
	r := Assess(planOf(rc))

	if r.Findings[0].Kind != KindUnsupported {
		t.Fatalf("Kind = %v, want unsupported", r.Findings[0].Kind)
	}
	if g, ok := gapOf(r.Coverage, GapDataLossUnassessed); ok {
		t.Errorf("an unreadable operation was counted as a destroy: %+v", g)
	}
}

// An unrecognised provider already carries the caveat on the finding itself.
// It is still a destroyed type the list does not answer for, so it belongs in
// the count too - the roll-up is about the plan, not about which of the two
// ways the reader was told.
func TestUnrecognisedProviderJoinsTheCount(t *testing.T) {
	rc := change("cloudflare_record.www", "cloudflare_record", tfjson.ActionDelete)
	rc.ProviderName = "registry.terraform.io/cloudflare/cloudflare"
	r := Assess(planOf(rc))

	g, ok := gapOf(r.Coverage, GapDataLossUnassessed)
	if !ok {
		t.Fatalf("no %s gap: %+v", GapDataLossUnassessed, r.Coverage.Gaps)
	}
	if g.Count != 1 || g.Of != 1 {
		t.Errorf("Count/Of = %d/%d, want 1/1", g.Count, g.Of)
	}
}

// The sentence must not claim the types hold data, and must not claim they do
// not. It says the question was not asked.
func TestTheSentenceClaimsNeitherWay(t *testing.T) {
	r := Assess(planOf(change("aws_review_probe.a", "aws_review_probe", tfjson.ActionDelete)))
	g, _ := gapOf(r.Coverage, GapDataLossUnassessed)

	for _, forbidden := range []string{"safe", "harmless", "will lose", "loses data"} {
		if strings.Contains(strings.ToLower(g.Detail), forbidden) {
			t.Errorf("detail claims an answer it does not have (%q): %s", forbidden, g.Detail)
		}
	}
	if !strings.Contains(g.Detail, "not been assessed") {
		t.Errorf("detail does not say the question went unasked: %s", g.Detail)
	}
}

// NO TYPE NAME REACHES THE OUTPUT FROM HERE. A resource type is not an
// attribute value, but it is not needed to state this gap either, and a
// sentence listing types would grow without bound on a large plan.
func TestTheSentenceNamesNoType(t *testing.T) {
	r := Assess(planOf(change("aws_review_probe.a", "aws_review_probe", tfjson.ActionDelete)))
	g, _ := gapOf(r.Coverage, GapDataLossUnassessed)
	if strings.Contains(g.Detail, "aws_review_probe") {
		t.Errorf("detail names a type: %s", g.Detail)
	}
}
