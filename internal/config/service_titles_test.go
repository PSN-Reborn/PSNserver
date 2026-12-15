package config

import "testing"

func TestParseServiceTitles(t *testing.T) {
	titles, err := parseServiceTitles(" NPWR00001_00,NPWR00002_00,NPWR00001_00 ")
	if err != nil || len(titles) != 2 || titles[0] != "NPWR00001_00" || titles[1] != "NPWR00002_00" {
		t.Fatalf("titles=%v err=%v", titles, err)
	}
	for _, value := range []string{"", "*", "NPWR00001_00,", "NPWR00001_00/other", "NPUB31419"} {
		if _, err := parseServiceTitles(value); err == nil {
			t.Fatalf("accepted invalid title list %q", value)
		}
	}
}
