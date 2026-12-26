package workspace

import (
	"strconv"
)

// MatchAt says which of how many matches is the current one.
func MatchAt(at, of int) string { return strconv.Itoa(at) + "/" + strconv.Itoa(of) }
