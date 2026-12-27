package httpvalidator

import "github.com/erraggy/oastools/internal/issuecap"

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
		max:      issuecap.Limit(maxIssues, issuecap.DefaultMax),
		maxBytes: issuecap.Limit(maxIssueBytes, issuecap.DefaultMaxBytes),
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
