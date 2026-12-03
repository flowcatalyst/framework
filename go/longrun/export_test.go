package longrun

import "time"

// SetRepairFirstDelay sets the longest wait before the repair loop's first pass, for the tests of
// the loop. Call it before any application is started.
func SetRepairFirstDelay(d time.Duration) { repairFirstDelay = d }

// SelectOverdue is the repair loop's look, for the test of what it costs.
const SelectOverdue = selectOverdue
