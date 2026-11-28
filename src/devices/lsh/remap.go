package lsh

import (
	"OpenLinkHub/src/common"
	"OpenLinkHub/src/led"
	"OpenLinkHub/src/logger"
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
)

// The hub assigns channel numbers at power-up and may hand them out in a
// different order after a cold boot. Every DeviceProfile map is keyed by
// channel, so without correction a fan inherits whatever settings the previous
// occupant of its slot had. Each profile therefore records the channel -> serial
// table it was saved against (ChannelSerials). At startup, before getDevices()
// applies the profile by channel, the saved table is compared with the live one
// and every channel-keyed structure is re-keyed through an old -> new move table.

const positionPrefix = "item_"

// parseHubChannels walks the hub device table (same layout as getDevices) and
// returns channel -> device serial for every populated slot. A repeated serial is
// suffixed with "#<n>" in channel order so the table stays injective.
func parseHubChannels(response []byte) map[int]string {
	live := map[int]string{}
	if len(response) < 8 {
		return live
	}
	channels := int(response[6])
	data := response[7:]
	position := 0
	seen := map[string]int{}
	for i := 1; i <= channels; i++ {
		if position+8 > len(data) {
			break
		}
		deviceIdLen := int(data[position+7])
		if deviceIdLen == 0 {
			position += 8
			continue
		}
		end := position + 8 + deviceIdLen
		if end > len(data) {
			break
		}
		serial := string(data[position+8 : end])
		if n := seen[serial]; n > 0 {
			live[i] = fmt.Sprintf("%s#%d", serial, n)
		} else {
			live[i] = serial
		}
		seen[serial]++
		position = end
	}
	return live
}

// buildChannelMoves returns old channel -> new channel for the devices in live,
// based on the serials recorded in prev. A live slot whose serial is unknown
// keeps its data only if prev had no record for that slot; a slot that used to
// hold a different serial gets nothing, so a new fan never inherits another
// fan's settings. Returns nil when prev is nil (legacy profile), when nothing
// could be mapped, or when every mapping is the identity.
func buildChannelMoves(prev, live map[int]string) map[int]int {
	if prev == nil || len(live) == 0 {
		return nil
	}
	bySerial := make(map[string]int, len(prev))
	for ch, serial := range prev {
		bySerial[serial] = ch
	}
	move := make(map[int]int, len(live))
	for ch, serial := range live {
		if old, ok := bySerial[serial]; ok {
			move[old] = ch
			continue
		}
		if _, taken := prev[ch]; !taken {
			move[ch] = ch
		}
	}
	if len(move) == 0 {
		return nil
	}
	identity := len(move) == len(live)
	for old, ch := range move {
		if old != ch {
			identity = false
			break
		}
	}
	if identity {
		return nil
	}
	return move
}

// remapIntKeys re-keys m through move, dropping entries whose key is not mapped.
func remapIntKeys[V any](m map[int]V, move map[int]int) map[int]V {
	if m == nil {
		return nil
	}
	out := make(map[int]V, len(m))
	for old, v := range m {
		if ch, ok := move[old]; ok {
			out[ch] = v
		}
	}
	return out
}

// remapProfile re-keys every channel-keyed field of p in place. p must be the
// pointer held in UserProfiles, since DeviceProfile and OriginalProfile alias it.
func remapProfile(p *DeviceProfile, move map[int]int) {
	p.SpeedProfiles = remapIntKeys(p.SpeedProfiles, move)
	p.RGBProfiles = remapIntKeys(p.RGBProfiles, move)
	p.Labels = remapIntKeys(p.Labels, move)
	p.RGBProbes = remapIntKeys(p.RGBProbes, move)
	p.MinTemps = remapIntKeys(p.MinTemps, move)
	p.MaxTemps = remapIntKeys(p.MaxTemps, move)
	p.ExternalAdapter = remapIntKeys(p.ExternalAdapter, move)
	p.LCDModes = remapIntKeys(p.LCDModes, move)
	p.LCDImages = remapIntKeys(p.LCDImages, move)
	p.LCDRotations = remapIntKeys(p.LCDRotations, move)
	p.LCDDevices = remapIntKeys(p.LCDDevices, move)
	p.LCDBrightness = remapIntKeys(p.LCDBrightness, move)
	p.CommanderDuoOverride = remapIntKeys(p.CommanderDuoOverride, move)
	p.SubDeviceRGBProfiles = remapIntKeys(p.SubDeviceRGBProfiles, move)
	p.RGBOverride = remapIntKeys(p.RGBOverride, move)
	p.RGBPerLed = remapIntKeys(p.RGBPerLed, move)
	p.Timewarp = remapIntKeys(p.Timewarp, move)

	// RGBProbes values are probe channel ids, not just keys.
	for ch, probe := range p.RGBProbes {
		if probe <= 0 {
			continue
		}
		if moved, ok := move[probe]; ok {
			p.RGBProbes[ch] = moved
		} else {
			p.RGBProbes[ch] = 0
		}
	}

	positions := make([]string, 0, len(p.Positions))
	for _, item := range p.Positions {
		ch, ok := positionChannel(item)
		if !ok {
			continue
		}
		if moved, ok := move[ch]; ok {
			positions = append(positions, positionItem(moved))
		}
	}
	p.Positions = positions
}

// reconcilePositions keeps the saved WebUI card order for channels that are
// still present, drops the rest, and appends new channels in ascending order.
func reconcilePositions(saved []string, live []int) []string {
	pending := make(map[int]bool, len(live))
	for _, ch := range live {
		pending[ch] = true
	}
	out := make([]string, 0, len(live))
	for _, item := range saved {
		ch, ok := positionChannel(item)
		if !ok || !pending[ch] {
			continue
		}
		out = append(out, item)
		pending[ch] = false
	}
	missing := make([]int, 0, len(pending))
	for ch, isMissing := range pending {
		if isMissing {
			missing = append(missing, ch)
		}
	}
	sort.Ints(missing)
	for _, ch := range missing {
		out = append(out, positionItem(ch))
	}
	return out
}

func positionItem(channelId int) string {
	return fmt.Sprintf("%s%d", positionPrefix, channelId)
}

func positionChannel(item string) (int, bool) {
	if !strings.HasPrefix(item, positionPrefix) {
		return 0, false
	}
	channelId, err := strconv.Atoi(strings.TrimPrefix(item, positionPrefix))
	return channelId, err == nil
}

// profilePathForKey mirrors how loadDeviceProfiles derives the UserProfiles key
// from the file name: "default" is <serial>.json, anything else <serial>-<key>.json.
func profilePathForKey(serial, key string) string {
	if key == "default" {
		return pwd + "/database/profiles/" + serial + ".json"
	}
	return pwd + "/database/profiles/" + serial + "-" + key + ".json"
}

func describeMoves(move map[int]int) string {
	olds := make([]int, 0, len(move))
	for old, ch := range move {
		if old != ch {
			olds = append(olds, old)
		}
	}
	sort.Ints(olds)
	parts := make([]string, 0, len(olds))
	for _, old := range olds {
		parts = append(parts, fmt.Sprintf("%d->%d", old, move[old]))
	}
	return strings.Join(parts, ", ")
}

// remapProfilesBySerial aligns every loaded profile with the live channel table.
// It must run before getDevices() reads the profile maps by channel. Profiles are
// written to disk because saveDeviceProfile() reloads all of them afterwards.
func (d *Device) remapProfilesBySerial(live map[int]string) {
	if len(live) == 0 {
		logger.Log(logger.Fields{"serial": d.Serial}).Warn("Hub reported no devices, skipping channel remap")
		return
	}
	d.channelSerials = live

	var activeMove map[int]int
	for key, profile := range d.UserProfiles {
		if profile == nil {
			continue
		}
		if profile.ChannelSerials == nil {
			profile.ChannelSerials = maps.Clone(live)
			d.writeProfile(key, profile)
			logger.Log(logger.Fields{"serial": d.Serial, "profile": key}).Info("Adopted channel serials for device profile")
			continue
		}
		if move := buildChannelMoves(profile.ChannelSerials, live); move != nil {
			remapProfile(profile, move)
			logger.Log(logger.Fields{"serial": d.Serial, "profile": key, "moves": describeMoves(move)}).Info("Remapped device channels by serial")
			if profile.Active {
				activeMove = move
			}
		}
		if !maps.Equal(profile.ChannelSerials, live) {
			profile.ChannelSerials = maps.Clone(live)
			d.writeProfile(key, profile)
		}
	}

	if activeMove != nil {
		d.remapLedProfile(activeMove)
	}
}

func (d *Device) writeProfile(key string, profile *DeviceProfile) {
	profile.Path = profilePathForKey(d.Serial, key)
	if err := common.SaveJsonData(profile.Path, profile); err != nil {
		logger.Log(logger.Fields{"error": err, "location": profile.Path}).Error("Unable to save remapped device profile")
	}
}

// remapLedProfile moves the hardware-lights LED profile with the fans.
func (d *Device) remapLedProfile(move map[int]int) {
	profile := led.LoadProfile(d.Serial)
	if profile == nil || profile.Devices == nil {
		return
	}
	profile.Devices = remapIntKeys(profile.Devices, move)
	led.SaveProfile(d.Serial, *profile)
}
