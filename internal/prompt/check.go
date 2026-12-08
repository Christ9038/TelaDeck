package prompt

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Issue is a format problem, in both UI languages. Nothing is auto-corrected.
type Issue struct {
	En string `json:"en"`
	Zh string `json:"zh"`
}

var (
	baseSections = []string{"integrated_multimodal_description", "overall_soundscape", "non_diegetic_music"}
	refSections  = []string{"subject_definitions", "summary", "retention_analysis", "detailed_description", "overall_soundscape", "non_diegetic_music"}
	labelRe      = regexp.MustCompile(`<(Picture|Video|Audio) (\d+)>`)
	cutRe        = regexp.MustCompile(`\[Shot (\d+)\] At (\d+):(\d+(?:\.\d+)?)`)
)

// Check compares a prompt with the skill's structural rules.
func Check(text string, p Plan) []Issue {
	issues := []Issue{}
	add := func(en, zh string, args ...any) {
		issues = append(issues, Issue{fmt.Sprintf(en, args...), fmt.Sprintf(zh, args...)})
	}
	sections := baseSections
	if p.Mode == Ref2VA {
		sections = refSections
	}
	last := -1
	for _, s := range sections {
		loc := regexp.MustCompile(`(?m)^` + s + `:`).FindStringIndex(text)
		switch {
		case loc == nil:
			add("missing section %s", "缺少段落 %s", s)
		case loc[0] < last:
			add("section %s is out of order", "段落 %s 顺序不对", s)
		default:
			last = loc[0]
		}
	}
	instruction := map[string]string{I2VA: "For the target video", FL2VA: "How the reference pictures align", L2VA: "How the reference pictures align"}
	if want := instruction[p.Mode]; want != "" && !strings.HasPrefix(strings.TrimSpace(text), want) {
		add("the first line should be the keyframe instruction", "第一行应为关键帧对齐说明")
	}
	// RefMods hold references whose count is unknown here.
	if len(p.refmods) == 0 {
		seen := map[string]bool{}
		for _, m := range labelRe.FindAllStringSubmatch(text, -1) {
			if n, _ := strconv.Atoi(m[2]); (n < 1 || n > p.counts[m[1]]) && !seen[m[0]] {
				seen[m[0]] = true
				add("%s does not match any input", "%s 没有对应的素材", m[0])
			}
		}
	}
	prev := 0.0
	for _, m := range cutRe.FindAllStringSubmatch(text, -1) {
		minutes, _ := strconv.Atoi(m[2])
		seconds, _ := strconv.ParseFloat(m[3], 64)
		at := float64(minutes)*60 + seconds
		// retention_analysis may repeat shot numbers; only timed cuts match.
		if at <= prev {
			add("Shot %s does not start later than the one before", "镜头 %s 的开始时间没有递增", m[1])
		}
		if at >= p.Seconds {
			add("Shot %s starts at or after the end of the video", "镜头 %s 的开始时间超出视频时长", m[1])
		}
		prev = at
	}
	return issues
}
