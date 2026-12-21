package main

import (
	"slices"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	now := time.UnixMilli(1733840000123)
	o, err := parse([]string{"-bind", "10.0.0.1:7946", "-join", "10.0.0.2:7946,10.0.0.3:7946"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if o.node.Address != "10.0.0.1:7946" || o.node.Generation != 1733840000123 ||
		!slices.Equal(o.node.Contacts, []string{"10.0.0.2:7946", "10.0.0.3:7946"}) {
		t.Errorf("joining node: %+v", o.node)
	}

	o, err = parse([]string{"-bind", "0.0.0.0:7946", "-advertise", "vs1:7946", "-initial-group", "vs1:7946,vs2:7946",
		"-generation", "0"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if o.node.Address != "vs1:7946" || o.node.Generation != 0 || len(o.node.InitialGroup) != 2 {
		t.Errorf("initial group member: %+v", o.node)
	}

	o, err = parse([]string{"-generation", "5"}, now)
	if err != nil || o.node.Generation != 5 {
		t.Errorf("explicit generation: %+v, %v", o.node, err)
	}
}

func TestParseRejects(t *testing.T) {
	for _, args := range [][]string{
		{"-bind", "0.0.0.0:7946"}, // all interfaces: nobody can reach that address
		{"-bind", ":7946"},
		{"-bind", "nonsense"},
		{"extra"},
		{"-unknown"},
		{"-initial-group", "127.0.0.1:7946"}, // a restart with the same flags would reuse generation 0
		{"-initial-group", "127.0.0.1:7946", "-generation", "3"},
	} {
		if _, err := parse(args, time.Now()); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
}
