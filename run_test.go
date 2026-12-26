package main

import "testing"

func TestRunCommandOutputScaleFlag(t *testing.T) {
	cmd := getRunCommand()
	flag := cmd.Flags().Lookup("output-scale")
	if flag == nil || flag.Shorthand != "s" || flag.DefValue != "4" {
		t.Fatalf("output-scale flag = %+v", flag)
	}
	if err := cmd.Flags().Set("output-scale", "3"); err != nil {
		t.Fatal(err)
	}
	scale, err := cmd.Flags().GetString("output-scale")
	if err != nil || scale != "3" {
		t.Fatalf("output-scale = %q, %v", scale, err)
	}
}
