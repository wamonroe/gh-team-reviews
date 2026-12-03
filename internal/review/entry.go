package review

import (
	"slices"
	"time"

	"github.com/wamonroe/gh-team-reviews/internal/github"
)

// Entry pairs a pull request with the context needed to judge whether it
// still needs the viewer's review.
type Entry struct {
	PR     github.PullRequest
	Viewer string
	// Team is the "org/slug" the PR is judged against, or empty to judge it
	// only as a direct request.
	Team string
	// Required is how many of the team's Members must approve. Zero follows
	// GitHub's rule instead: the PR waits on the team while its request is
	// pending, which ends when any member reviews. Members isn't needed then.
	Required int
	Members  []string
	// DismissedAt is when the viewer dismissed the PR, or zero if they
	// haven't.
	DismissedAt time.Time
}

// NeedsReview reports whether the PR belongs in the viewer's queue:
//
//   - the viewer is directly requested, or
//   - the viewer hasn't approved or requested changes, and either the team
//     follows GitHub's rule and its request is pending, or the team was
//     requested (now or at any point) and fewer than Required members have
//     approved.
//
// The viewer's comment-only reviews don't take a direct request or a team
// counting approvals off the queue. Under GitHub's rule they do, like any
// member's review, since GitHub clears the team's request.
func (e Entry) NeedsReview() bool {
	if e.PR.IsDraft || e.PR.AuthorLogin() == e.Viewer {
		return false
	}
	if e.DirectlyRequested() {
		return true
	}
	if _, decided := e.PR.ViewerDecidedAt(); decided || e.Team == "" {
		return false
	}
	if e.Required == 0 {
		return e.PR.TeamPending(e.Team)
	}
	return e.TeamRequested() && len(e.teamApprovals()) < e.Required
}

// DirectlyRequested reports whether the viewer has a pending review request,
// or had one that their comment-only reviews cleared: they haven't approved
// or requested changes since they were last asked.
func (e Entry) DirectlyRequested() bool {
	if slices.Contains(e.PR.PendingUsers(), e.Viewer) {
		return true
	}
	requestedAt, requested := e.PR.UserRequestedAt(e.Viewer)
	if !requested {
		return false
	}
	decidedAt, decided := e.PR.ViewerDecidedAt()
	return !decided || decidedAt.Before(requestedAt)
}

func (e Entry) TeamRequested() bool {
	if e.Team == "" {
		return false
	}
	_, requested := e.PR.TeamRequestedAt(e.Team)
	return requested
}

// Dismissed reports whether the viewer dismissed the PR and neither they nor
// the team have been asked to review since.
func (e Entry) Dismissed() bool {
	if e.DismissedAt.IsZero() {
		return false
	}
	if at, ok := e.PR.UserRequestedAt(e.Viewer); ok && at.After(e.DismissedAt) {
		return false
	}
	if e.Team != "" {
		if at, ok := e.PR.TeamRequestedAt(e.Team); ok && at.After(e.DismissedAt) {
			return false
		}
	}
	return true
}

// RequiredApprovals is how many approvals this entry is waiting on. A direct
// request waits only on the viewer's own review, whatever anyone else does,
// and a team following GitHub's rule waits on any one member.
func (e Entry) RequiredApprovals() int {
	if e.DirectlyRequested() || e.Required == 0 {
		return 1
	}
	return e.Required
}

// Approvals returns the approvals counting toward RequiredApprovals: team
// members whose latest review is an approval. Direct requests have none,
// since the viewer's pending review is the only one that counts, and nor do
// teams following GitHub's rule, which wait only while nobody has reviewed.
func (e Entry) Approvals() []string {
	if e.DirectlyRequested() || e.Required == 0 {
		return []string{}
	}
	return e.teamApprovals()
}

// Reason is "you" for direct requests and "team" for team requests.
func (e Entry) Reason() string {
	if e.DirectlyRequested() {
		return "you"
	}
	return "team"
}

func (e Entry) teamApprovals() []string {
	approvals := []string{}
	for _, login := range e.PR.Approvers() {
		if slices.Contains(e.Members, login) {
			approvals = append(approvals, login)
		}
	}
	return approvals
}
