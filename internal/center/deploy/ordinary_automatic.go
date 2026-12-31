package deploy

import "errors"

// ErrOrdinaryColdRequired means automatic selection refused before publishing an
// intent. The same request may be used for the ordinary cold upgrade.
var ErrOrdinaryColdRequired = errors.New("ordinary upgrade requires a cold copy")
