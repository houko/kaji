package protocol

// Importance ordering of a diff's files: the diff pane asks the daemon, once a session turn ends, which files explain the change best, and offers the answer as an order the reader applies (Amp's smart diff file ordering).
const (
	MsgCheckoutDiffRankReq  = "checkout.diff.rank.request"
	MsgCheckoutDiffRankResp = "checkout.diff.rank.response"
)

// DiffRankMinFiles and DiffRankMaxFiles bound the diffs worth ranking: one file has no order to choose, and above DiffRankMaxFiles the pane keeps the alphabetical tree.
const (
	DiffRankMinFiles = 2
	DiffRankMaxFiles = 500
)

// Where a CheckoutDiffRankResponse's order came from.
const (
	DiffRankSourceHeuristic = "heuristic"
	DiffRankSourceModel     = "model"
	// DiffRankSourceSkipped answers a diff outside DiffRankMinFiles..DiffRankMaxFiles files, with no order.
	DiffRankSourceSkipped = "skipped"
)

// CheckoutDiffRankFile is one changed file of the diff to rank, with the stats the ranking weighs.
type CheckoutDiffRankFile struct {
	Path      string `json:"path"`
	Status    string `json:"status,omitempty"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Generated bool   `json:"generated,omitempty"`
}

// CheckoutDiffRankRequest asks for the order a reviewer should read a diff's files in. Scope names the diff on the client (a turn id, or the working tree at a HEAD) and comes back unchanged.
type CheckoutDiffRankRequest struct {
	Cwd   string                 `json:"cwd"`
	Scope string                 `json:"scope"`
	Files []CheckoutDiffRankFile `json:"files"`
}

// CheckoutDiffRankResponse is the ranked order: every requested path once, generated files last. Paths is empty when Source is DiffRankSourceSkipped.
type CheckoutDiffRankResponse struct {
	Scope  string   `json:"scope"`
	Paths  []string `json:"paths,omitempty"`
	Source string   `json:"source"`
}
