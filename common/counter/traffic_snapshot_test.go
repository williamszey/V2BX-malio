package counter

import "testing"

func TestTrafficSnapshotKeepsNewBytes(t *testing.T) {
	counter := &TrafficCounter{}
	counter.Tx("fixture", 100)
	counter.Rx("fixture", 50)
	up, down, accept := counter.Snapshot("fixture")
	if up != 100 || down != 50 || counter.GetUpCount("fixture") != 100 {
		t.Fatal("Snapshot must not consume the counters")
	}
	counter.Tx("fixture", 25)
	counter.Rx("fixture", 10)
	accept()
	if counter.GetUpCount("fixture") != 25 || counter.GetDownCount("fixture") != 10 {
		t.Fatal("Accept must preserve bytes added after the snapshot")
	}
}
