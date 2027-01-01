package errordumper

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDumperReport(t *testing.T) {
	done := make(chan struct{})

	c := &Dumper{
		OnReport: func(v uint64, last error) {
			require.Equal(t, uint64(1), v)
			require.EqualError(t, last, "test error")
			close(done)
		},
	}
	c.Start()
	defer c.Stop()

	c.Add(fmt.Errorf("test error"))

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Errorf("should not happen")
	}
}

func TestDumperDoNotReport(t *testing.T) {
	c := &Dumper{
		OnReport: func(_ uint64, _ error) {
			t.Errorf("should not happen")
		},
	}
	c.Start()
	defer c.Stop()

	<-time.After(2 * time.Second)
}

func TestDumperThrottleFollowUpReports(t *testing.T) {
	reports := make(chan uint64, 10)

	c := &Dumper{
		OnReport: func(v uint64, last error) {
			require.EqualError(t, last, "test error")
			reports <- v
		},
		callbackPeriodOverride: 50 * time.Millisecond,
		followUpPeriodOverride: 1 * time.Second,
	}
	c.Start()
	defer c.Stop()

	c.Add(fmt.Errorf("test error"))

	select {
	case v := <-reports:
		require.Equal(t, uint64(1), v)
	case <-time.After(2 * time.Second):
		t.Fatal("first report did not arrive")
	}

	c.Add(fmt.Errorf("test error"))
	c.Add(fmt.Errorf("test error"))
	c.Add(fmt.Errorf("test error"))

	select {
	case v := <-reports:
		t.Fatalf("unexpected report with %d errors before followUpPeriod", v)
	case <-time.After(300 * time.Millisecond):
	}

	select {
	case v := <-reports:
		require.Equal(t, uint64(3), v)
	case <-time.After(2 * time.Second):
		t.Fatal("follow-up report did not arrive")
	}
}

func TestDumperResetAfterIdleWindow(t *testing.T) {
	reports := make(chan uint64, 10)

	c := &Dumper{
		OnReport: func(v uint64, _ error) {
			reports <- v
		},
		callbackPeriodOverride: 30 * time.Millisecond,
		followUpPeriodOverride: 400 * time.Millisecond,
	}
	c.Start()
	defer c.Stop()

	c.Add(fmt.Errorf("test error"))
	<-reports

	// wait for an empty follow-up window, which restores the fast reporting period
	time.Sleep(600 * time.Millisecond)

	c.Add(fmt.Errorf("test error"))

	select {
	case <-reports:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("report was not emitted with the fast period")
	}
}

func TestDumperReportPendingOnStop(t *testing.T) {
	var reports []uint64

	c := &Dumper{
		OnReport: func(v uint64, last error) {
			require.EqualError(t, last, "test error")
			reports = append(reports, v)
		},
	}
	c.Start()
	c.Add(fmt.Errorf("test error"))
	c.Add(fmt.Errorf("test error"))
	c.Stop()

	require.Equal(t, []uint64{2}, reports)
}
