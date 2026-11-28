package lsh

import (
	"OpenLinkHub/src/rgb"
	"maps"
	"reflect"
	"slices"
	"testing"
)

func TestBuildChannelMoves(t *testing.T) {
	tests := []struct {
		name string
		prev map[int]string
		live map[int]string
		want map[int]int
	}{
		{
			name: "full permutation",
			prev: map[int]string{1: "A", 2: "B", 3: "C"},
			live: map[int]string{1: "C", 2: "A", 3: "B"},
			want: map[int]int{3: 1, 1: 2, 2: 3},
		},
		{
			name: "fan removed is identity",
			prev: map[int]string{1: "A", 2: "B", 3: "C"},
			live: map[int]string{1: "A", 3: "C"},
			want: nil,
		},
		{
			name: "fan added at fresh slot is identity",
			prev: map[int]string{1: "A", 2: "B"},
			live: map[int]string{1: "A", 2: "B", 4: "D"},
			want: nil,
		},
		{
			name: "replaced in same slot drops old data",
			prev: map[int]string{1: "A", 2: "B"},
			live: map[int]string{1: "A", 2: "X"},
			want: map[int]int{1: 1},
		},
		{
			name: "legacy profile",
			prev: nil,
			live: map[int]string{1: "A"},
			want: nil,
		},
		{
			name: "empty live",
			prev: map[int]string{1: "A"},
			live: map[int]string{},
			want: nil,
		},
		{
			name: "two fans swapped among others",
			prev: map[int]string{13: "LX", 15: "QX-A", 16: "PUMP", 18: "QX-B"},
			live: map[int]string{13: "LX", 15: "QX-B", 16: "PUMP", 18: "QX-A"},
			want: map[int]int{13: 13, 15: 18, 16: 16, 18: 15},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildChannelMoves(tc.prev, tc.live)
			if !maps.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseHubChannelsDuplicateSerials(t *testing.T) {
	// 3 slots: "AB", empty, "AB" again.
	response := []byte{0, 0, 0, 0, 0, 0, 3}
	slot := func(serial string) []byte {
		header := []byte{0, 0, 1, 1, 0, 0, 0, byte(len(serial))}
		return append(header, []byte(serial)...)
	}
	response = append(response, slot("AB")...)
	response = append(response, []byte{0, 0, 0, 0, 0, 0, 0, 0}...)
	response = append(response, slot("AB")...)

	got := parseHubChannels(response)
	want := map[int]string{1: "AB", 3: "AB#1"}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if len(parseHubChannels([]byte{1, 2})) != 0 {
		t.Fatal("short response must yield an empty table")
	}
}

func TestRemapProfileMovesEverythingInPlace(t *testing.T) {
	// Fixture shaped like the real hub profile: channels 1-5 and 13-19,
	// three QX fans at 15, 18, 19. Live table swaps 15 and 18.
	profile := &DeviceProfile{
		Labels: map[int]string{
			1: "SIDE 1", 2: "SIDE 2", 3: "BOTTOM 3", 4: "Side", 5: "BOTTOM 1",
			13: "FRONT", 14: "Front top", 15: "AIO 2", 16: "PUMP", 17: "FRONT BOTTOM", 18: "AIO 1", 19: "AIO 3",
		},
		SpeedProfiles: map[int]string{15: "Performance", 18: "Quiet"},
		RGBProbes:     map[int]int{15: 18, 18: 0, 19: 15},
		RGBOverride:   map[int]map[int]RGBOverride{15: {0: {Enabled: true}}},
		RGBPerLed:     map[int]map[int]map[int]rgb.Color{18: {0: {0: {Red: 255}}}},
		Positions:     []string{"item_16", "item_18", "item_15", "item_19", "bogus"},
	}
	prev := map[int]string{1: "L1", 2: "L2", 3: "L3", 4: "L4", 5: "L5", 13: "L6", 14: "R1", 15: "QX-A", 16: "PUMP", 17: "R2", 18: "QX-B", 19: "QX-C"}
	live := maps.Clone(prev)
	live[15], live[18] = prev[18], prev[15]

	move := buildChannelMoves(prev, live)
	before := profile
	remapProfile(profile, move)
	if profile != before {
		t.Fatal("remapProfile must edit the profile in place")
	}

	if profile.Labels[18] != "AIO 2" || profile.Labels[15] != "AIO 1" || profile.Labels[19] != "AIO 3" {
		t.Fatalf("labels did not follow serials: %v", profile.Labels)
	}
	if profile.Labels[1] != "SIDE 1" || len(profile.Labels) != 12 {
		t.Fatalf("unrelated labels changed: %v", profile.Labels)
	}
	if profile.SpeedProfiles[18] != "Performance" || profile.SpeedProfiles[15] != "Quiet" {
		t.Fatalf("speed profiles did not move: %v", profile.SpeedProfiles)
	}
	// Probe values are channel ids: 15's probe pointed at 18 (now 15); 19's pointed at 15 (now 18).
	if profile.RGBProbes[18] != 15 || profile.RGBProbes[19] != 18 || profile.RGBProbes[15] != 0 {
		t.Fatalf("probe values did not move: %v", profile.RGBProbes)
	}
	if !profile.RGBOverride[18][0].Enabled || profile.RGBPerLed[15][0][0].Red != 255 {
		t.Fatalf("nested maps did not move: %v %v", profile.RGBOverride, profile.RGBPerLed)
	}
	wantPositions := []string{"item_16", "item_15", "item_18", "item_19"}
	if !slices.Equal(profile.Positions, wantPositions) {
		t.Fatalf("positions = %v, want %v", profile.Positions, wantPositions)
	}
}

func TestRemapProfileDropsUnmappedChannel(t *testing.T) {
	profile := &DeviceProfile{
		Labels:    map[int]string{1: "A fan", 2: "B fan"},
		Positions: []string{"item_2", "item_1"},
	}
	move := buildChannelMoves(map[int]string{1: "A", 2: "B"}, map[int]string{1: "A", 2: "X"})
	remapProfile(profile, move)
	if !reflect.DeepEqual(profile.Labels, map[int]string{1: "A fan"}) {
		t.Fatalf("replacement fan inherited data: %v", profile.Labels)
	}
	if !slices.Equal(profile.Positions, []string{"item_1"}) {
		t.Fatalf("positions = %v", profile.Positions)
	}
}

func TestReconcilePositions(t *testing.T) {
	got := reconcilePositions([]string{"item_16", "item_99", "item_1", "junk", "item_1"}, []int{1, 16, 5, 3})
	want := []string{"item_16", "item_1", "item_3", "item_5"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestProfilePathForKey(t *testing.T) {
	old := pwd
	pwd = "/cfg"
	defer func() { pwd = old }()
	if got := profilePathForKey("S", "default"); got != "/cfg/database/profiles/S.json" {
		t.Fatal(got)
	}
	if got := profilePathForKey("S", "quiet"); got != "/cfg/database/profiles/S-quiet.json" {
		t.Fatal(got)
	}
}
