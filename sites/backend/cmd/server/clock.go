package main

import "time"

// clock is where a service that reads the time reads it: the real one.
func clock() time.Time { return time.Now() }
