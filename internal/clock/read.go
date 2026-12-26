package clock

import "time"

// Read reads the state of the system clock once, without a Monitor and
// without its overrides: whether the clock is synchronized and its maximum
// error, 16 s when nothing bounds it.
func Read() (synced bool, maxErr time.Duration, err error) {
	st, err := systemSource().read()
	return st.synced, st.maxErr, err
}
