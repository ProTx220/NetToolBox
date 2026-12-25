// Package nettoolbox carries the texts of the licenses inside the program, for people who have
// downloaded nothing but the executable: `nettoolbox licenses` prints them.
package nettoolbox

import _ "embed"

// License is the license of NetToolBox itself.
//
//go:embed LICENSE
var License string

// ThirdParty has the licenses of everything built into the program; made by packaging/licenses.
//
//go:embed THIRD_PARTY_LICENSES.txt
var ThirdParty string
