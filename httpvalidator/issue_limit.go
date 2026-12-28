package httpvalidator

import "github.com/erraggy/oastools/internal/issuecap"

// The limits of a result whose caller set none. They are lower than those of the
// tools that read a document (issuecap.DefaultMax and DefaultMaxBytes) on
// purpose. A large real document can have tens of thousands of issues. A request
// sent in good faith has nowhere near as many errors, a remote party chooses it
// while a server runs, and many can be in flight at once.
const (
	defaultMaxIssues     = 10_000
	defaultMaxIssueBytes = 16 << 20
)

// issueOverhead stands for what an issue holds beside its text, so that issues
// with next to no text are limited by size as well.
const issueOverhead = 64

// issueSize is about how much text output writes for an issue. The path and the
// message hold everything a request, a response or a document chose: this
// package sets no other text field of an issue.
func issueSize(issue ValidationError) int {
	return len(issue.Path) + len(issue.Message) + issueOverhead
}

// keptIssues keeps the first errors, or the first warnings, of one result in
// the order of compareIssues, and counts the rest. The zero value keeps
// all of them. The keeper is made for the first issue, so a valid request pays
// nothing for it.
type keptIssues struct {
	max, maxBytes int
	keeper        *issuecap.Keeper[ValidationError]
}

// newKeptIssues reads the limits a caller set (see Validator.MaxIssues).
func newKeptIssues(maxIssues, maxIssueBytes int) keptIssues {
	return keptIssues{
		max:      issuecap.Limit(maxIssues, defaultMaxIssues),
		maxBytes: issuecap.Limit(maxIssueBytes, defaultMaxIssueBytes),
	}
}

// offer adds an issue to list if it may still be among the first.
func (k *keptIssues) offer(list *[]ValidationError, issue ValidationError) {
	if k.keeper == nil {
		k.keeper = &issuecap.Keeper[ValidationError]{
			Max:      k.max,
			MaxBytes: k.maxBytes,
			Size:     issueSize,
			Compare:  compareIssues,
		}
	}
	k.keeper.Offer(list, issue)
}

// finish leaves in list the issues kept, in order, and returns how many were
// found and not kept.
func (k *keptIssues) finish(list *[]ValidationError) (omitted int) {
	if k.keeper != nil {
		omitted = k.keeper.Finish(list)
	}
	*k = keptIssues{}
	return omitted
}
