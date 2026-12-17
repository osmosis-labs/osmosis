package types

import (
	"fmt"
	time "time"
)

type EndTimeInFutureError struct {
	EndTime   time.Time
	BlockTime time.Time
}

func (e EndTimeInFutureError) Error() string {
	return fmt.Sprintf("called GetArithmeticTwap with an end time in the future."+
		" (end time %s, current time %s)", e.EndTime, e.BlockTime)
}

type StartTimeAfterEndTimeError struct {
	StartTime time.Time
	EndTime   time.Time
}

func (e StartTimeAfterEndTimeError) Error() string {
	return fmt.Sprintf("called GetArithmeticTwap with a start time that is after the end time."+
		" (start time %s, end time %s)", e.StartTime, e.EndTime)
}

type InvalidRecordCountError struct {
	Actual   int
	Expected int
}

func (e InvalidRecordCountError) Error() string {
	return fmt.Sprintf("The number of records do not match, expected: %d\n got: %d", e.Expected, e.Actual)
}

type InvalidUpdateRecordError struct {
	RecordBlockHeight int64
	RecordTime        time.Time
	ActualBlockHeight int64
	ActualTime        time.Time
}

func (e InvalidUpdateRecordError) Error() string {
	return fmt.Sprintf("failed to update the record, the context time must be greater than record time; record: block %d at %s, actual: block %d at %s", e.RecordBlockHeight, e.RecordTime, e.ActualBlockHeight, e.ActualTime)
}
