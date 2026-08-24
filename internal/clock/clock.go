package clock

import "time"

type Clock interface {
	Now() time.Time
}

type Real struct{}

func (Real) Now() time.Time { return time.Now().UTC() }

type Fixed struct {
	Value time.Time
}

func (f *Fixed) Now() time.Time { return f.Value.UTC() }

func (f *Fixed) Advance(d time.Duration) { f.Value = f.Value.Add(d) }
