package main

import "testing"

func TestCheckReplaceSize(t *testing.T) {
	cases := []struct {
		existing, incoming int
		force, wantErr     bool
	}{
		{0, 10, false, false},          // first import
		{120000, 121000, false, false}, // new version, about the same size
		{120000, 1, false, true},       // a one-line file would wipe the dictionary
		{120000, 1, true, false},       // unless forced
	}
	for _, c := range cases {
		err := checkReplaceSize(c.existing, c.incoming, c.force)
		if (err != nil) != c.wantErr {
			t.Errorf("checkReplaceSize(%d, %d, %v) = %v, want error %v", c.existing, c.incoming, c.force, err, c.wantErr)
		}
	}
}

func TestParseLine_KeepsTraditional(t *testing.T) {
	e, ok := parseLine("說話 说话 [shuo1 hua4] /to speak/to talk/")
	if !ok {
		t.Fatal("parseLine rejected a valid line")
	}
	if e.Traditional != "說話" || e.Simplified != "说话" || e.Pinyin != "shuō huà" || e.Definition != "to speak; to talk" {
		t.Errorf("parseLine = %+v", e)
	}
	if _, ok := parseLine("not a line"); ok {
		t.Error("parseLine accepted an invalid line")
	}
}
