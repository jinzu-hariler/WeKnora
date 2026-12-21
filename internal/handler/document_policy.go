package handler

import (
	"regexp"
	"strings"
	"time"
)

// Explicit structured rows only. Similarity or two different numbers in prose
// are not grounds for withholding publication.
type businessRule struct{ key, start, end, value, line string }

var businessSeparator = regexp.MustCompile(`[，,；;|\t]`)
var businessPair = regexp.MustCompile(`[:：=]`)
var amount = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

func businessRules(text string) []businessRule {
	var rules []businessRule
	if !strings.Contains(text, "报价") && !strings.Contains(text, "政策") {
		return nil
	}
	for _, line := range strings.Split(text, "\n") {
		if len(line) > 1800 || (!strings.Contains(line, "报价") && !strings.Contains(line, "政策")) {
			continue
		}
		fields := map[string]string{}
		valid := true
		for _, part := range businessSeparator.Split(line, -1) {
			pair := businessPair.Split(part, 2)
			if len(pair) != 2 {
				continue
			}
			key := strings.TrimSpace(pair[0])
			if fields[key] != "" {
				valid = false
				break
			}
			fields[key] = strings.ToLower(strings.TrimSpace(pair[1]))
		}
		start, end := fields["生效日期"], fields["截止日期"]
		_, e1 := time.Parse("2006-01-02", start)
		_, e2 := time.Parse("2006-01-02", end)
		if !valid || e1 != nil || e2 != nil || start > end {
			continue
		}
		cols := []string{"媒体", "点位", "地区", "币种", "计价单位", "价格类型"}
		v := fields["报价"]
		if v == "" {
			cols = []string{"平台", "范围", "行为"}
			v = fields["政策"]
			if v != "允许" && v != "禁止" {
				continue
			}
		} else {
			if !amount.MatchString(v) {
				continue
			}
			if strings.Contains(v, ".") {
				v = strings.TrimRight(strings.TrimRight(v, "0"), ".")
			}
			v = strings.TrimLeft(v, "0")
		}
		var key []string
		for _, col := range cols {
			if fields[col] == "" {
				valid = false
				break
			}
			key = append(key, fields[col])
		}
		if valid {
			rules = append(rules, businessRule{strings.Join(key, "\x00"), start, end, v, line})
		}
		if len(rules) >= 100 {
			break
		}
	}
	return rules
}
func businessConflict(left, right string) string {
	a, b := businessRules(left), businessRules(right)
	for _, x := range a {
		for _, y := range b {
			if x.key == y.key && x.start <= y.end && y.start <= x.end && x.value != y.value {
				return "相同条件下的有效期重叠，请核对原文\n" + x.line + "\n" + y.line
			}
		}
	}
	return ""
}
