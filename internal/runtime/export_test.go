// SPDX-License-Identifier: Apache-2.0

package runtime

// LeaderLockContentionCount returns how many times Run observed an already-held
// leader lock before acquiring leadership or exiting.
func (o *Orchestrator) LeaderLockContentionCount() int64 {
	return o.lockContended.Load()
}
