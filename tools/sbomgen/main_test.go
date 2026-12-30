package main

import "testing"

func TestDetectLicenseText(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{"mit", "Permission is hereby granted, free of charge, to any person", "MIT"},
		{"apache", "Apache License\nVersion 2.0, January 2004", "Apache-2.0"},
		{"bsd3", "Redistribution and use in source and binary forms ... Neither the name of the copyright holder", "BSD-3-Clause"},
		{"bsd2", "Redistribution and use in source and binary forms, with or without modification", "BSD-2-Clause"},
		{"isc", "Permission to use, copy, modify, and/or distribute this software for any purpose", "ISC"},
		{"unknown", "All rights reserved. Proprietary.", ""},
	}
	for _, c := range cases {
		if got := detectLicenseText(c.text); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestLockLineRegex(t *testing.T) {
	m := lockLineRe.FindStringSubmatch("pdf2docx==0.5.13")
	if m == nil || m[1] != "pdf2docx" || m[2] != "0.5.13" {
		t.Fatalf("lock line match failed: %v", m)
	}
	if lockLineRe.FindStringSubmatch("    # via pdf2docx") != nil {
		t.Fatal("comment line must not match")
	}
}
