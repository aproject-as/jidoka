// Package revision says whether a client and a server of the Tsune API can work together. When they
// cannot, it says which of the two a person must update.
package revision

// Side is one side of a call, the client or the server.
type Side struct {
	// Revision is the API revision that the side was built with.
	Revision int32
	// OldestAccepted is the oldest revision of the other side that this one works with.
	OldestAccepted int32
}

// The key is the revision, so two pull requests that take the same one do not merge or do not compile.
var changes = [...]string{
	1:  "The server reports its API revision.",
	2:  "GetMe and each job name the server.",
	3:  "The API no longer lists factory files that are out of date.",
	4:  "Each job names its group.",
	5:  "TOKEN_ROLE_ANY is gone.",
	6:  "A gate names its run, and approve and deny can name the run that the person read.",
	7:  "ListJobs finds jobs by the start of the ID.",
	8:  "ListJobs has a view for the inbox.",
	9:  "The change at a gate has the parents of a merge, where the work starts, and whether there is a repository.",
	10: "GetJob says how far the job is in the steps of its pipeline.",
	11: "Each job says since when it waits for a person, or when it failed.",
}

const (
	current      = int32(len(changes) - 1)
	oldestClient = 1
	oldestServer = 1
)

// Client is a client that is built from this source.
func Client() Side { return Side{Revision: current, OldestAccepted: oldestServer} }

// Server is a server that is built from this source.
func Server() Side { return Side{Revision: current, OldestAccepted: oldestClient} }

// Verdict says what a person must do before a client and a server can work together.
type Verdict int

const (
	// Compatible means that nothing needs an update.
	Compatible Verdict = iota
	// UpdateClient means that the server no longer accepts the client.
	UpdateClient
	// UpdateServer means that the client can no longer use the server.
	UpdateServer
)

// Check compares a client with the server that it calls. A server that reports no revision has the
// revision 0, which is older than every client accepts.
func Check(client, server Side) Verdict {
	switch {
	case server.Revision < client.OldestAccepted:
		return UpdateServer
	case client.Revision < server.OldestAccepted:
		return UpdateClient
	default:
		return Compatible
	}
}
