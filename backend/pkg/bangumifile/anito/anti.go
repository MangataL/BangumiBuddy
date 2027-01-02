package anito

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/golang-lru/v2"
	"github.com/nssteinbrenner/anitogo"

	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

const (
	nameCacheSize      = 512
	maxCachedNameBytes = 1024
)

// 只保留与订阅规则无关的原始信息。episodeNumbers 只读，偏移作用于每次新生成的 []int。
type parsedName struct {
	normalized        string
	episodeNumbers    []string
	animeTitle        string
	releaseGroup      string
	season            int
	hasExplicitSeason bool
	ambiguous         bool
}

type parser struct {
	names *lru.Cache[string, parsedName]
}

func NewParser() bangumifile.Parser {
	names, err := lru.New[string, parsedName](nameCacheSize)
	if err != nil {
		panic(err)
	}
	return &parser{names: names}
}

func parseSeasonMeta(anitogoMeta *anitogo.Elements) (season int, hasExplicit bool, ambiguous bool) {
	season = 1
	if len(anitogoMeta.AnimeSeason) == 0 {
		return season, false, false
	}
	if s, err := strconv.Atoi(anitogoMeta.AnimeSeason[0]); err == nil {
		season = s
		hasExplicit = true
	}
	return season, hasExplicit, len(anitogoMeta.AnimeSeason) > 1
}

func (name parsedName) mergeLocationWithMeta(episodes []int) ([]int, bool) {
	metaEpisodes, metaAmbiguous, metaErr := name.defaultEpisodes()
	if metaErr != nil || (!metaAmbiguous && len(metaEpisodes) <= 1) {
		return episodes, false
	}
	if !metaAmbiguous && len(metaEpisodes) > 1 && metaEpisodes[0] == episodes[0] {
		return metaEpisodes, false
	}
	return episodes, true
}

func (p *parser) resolveEpisodes(fileName string, name parsedName, location string) ([]int, bool, error) {
	if location == "" {
		return name.defaultEpisodes()
	}
	episodes, ambiguous, err := p.parseEpisodesWithLocation(fileName, location)
	if err == nil && !ambiguous && len(episodes) == 1 {
		episodes, ambiguous = name.mergeLocationWithMeta(episodes)
	}
	return episodes, ambiguous, err
}

func applyEpisodeOffset(episodes []int, offset int) (episode int, ambiguous bool) {
	if len(episodes) == 0 {
		return offset, false // 宽松模式允许无法识别集数的文件名。
	}
	for i := range episodes {
		episodes[i] += offset
		if len(episodes) > 1 && episodes[i] <= 0 {
			ambiguous = true
		}
	}
	return episodes[0], ambiguous
}

func firstNonEmpty(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}

func parseName(fileName string) (parsedName, string) {
	raw, normalized, fractional := parserNames(fileName)
	meta := anitogo.Parse(normalized, anitogo.DefaultOptions)
	season, explicit, ambiguous := parseSeasonMeta(meta)
	return parsedName{
		normalized:        normalized,
		episodeNumbers:    meta.EpisodeNumber,
		animeTitle:        meta.AnimeTitle,
		releaseGroup:      meta.ReleaseGroup,
		season:            season,
		hasExplicitSeason: explicit,
		ambiguous:         ambiguous || fractional,
	}, raw
}

func (p *parser) Parse(ctx context.Context, fileName string, opts ...bangumifile.ParserOption) (bangumifile.BangumiFile, error) {
	options := &bangumifile.ParseOptions{}
	for _, opt := range opts {
		opt(options)
	}
	cacheable := len(fileName) <= maxCachedNameBytes
	if !options.PreserveOriginName {
		fileName = filepath.Base(fileName)
	}

	var name parsedName
	var hit bool
	if cacheable {
		name, hit = p.names.Get(fileName)
		if !hit {
			// 文件名可能是整份种子清单的子串，避免缓存持有原始大字符串。
			fileName = strings.Clone(fileName)
		}
	}
	var raw string
	if !hit {
		name, raw = parseName(fileName)
	}

	episodes, ambiguous, err := p.resolveEpisodes(fileName, name, options.EpisodeLocation)
	if err != nil && !options.IgnoreValidateEpisode {
		return bangumifile.BangumiFile{}, err
	}
	if !hit {
		// 全角字符或连集展开可能改变标题、字幕组。仅在成功或宽松返回时补读原文。
		if raw != name.normalized {
			original := anitogo.Parse(raw, anitogo.DefaultOptions)
			name.animeTitle = firstNonEmpty(original.AnimeTitle, name.animeTitle)
			name.releaseGroup = firstNonEmpty(original.ReleaseGroup, name.releaseGroup)
		}
		if cacheable && err == nil {
			p.names.Add(fileName, name)
		}
	}
	return name.result(episodes, ambiguous, options.EpisodeOffset), nil
}

func (name parsedName) result(episodes []int, ambiguous bool, offset int) bangumifile.BangumiFile {
	episode, offsetAmbiguous := applyEpisodeOffset(episodes, offset)
	return bangumifile.BangumiFile{
		Season:            name.season,
		HasExplicitSeason: name.hasExplicitSeason,
		Episode:           episode,
		Episodes:          episodes,
		AmbiguousEpisodes: ambiguous || offsetAmbiguous || name.ambiguous,
		AnimeTitle:        name.animeTitle,
		ReleaseGroup:      name.releaseGroup,
	}
}

var (
	reEpisodeWithPrefixHua          = regexp.MustCompile(`第(\d{1,4})话`)
	reEpisodeNoPrefixHua            = regexp.MustCompile(`(\d{1,4})话`)
	reEpisodeWithPrefixJi           = regexp.MustCompile(`第(\d{1,4})集`)
	reEpisodeNoPrefixJi             = regexp.MustCompile(`(\d{1,4})集`)
	reEpisodeWithPrefixTradHua      = regexp.MustCompile(`第(\d{1,4})話`)
	reFractionalChineseCounter      = regexp.MustCompile(`(\d{1,4})\.(\d{1,2})\s*(?:话|話|集)`)
	reJoinedLeadingEpisodeBeforeHua = regexp.MustCompile(`(\d{1,4})(\s*(?:\+|&|~|,|、|/|-|\||·|・|至|到|(?i:\bto\b))\s*)(?:第)?(\d{1,4})話`)
	reJoinedNumericPair             = regexp.MustCompile(`(\d{1,4})話?(?:\s*(?:\+|&|~|,|、|/|\||·|・|至|到|(?i:\bto\b))\s*(?:[Ee][Pp]?|第)?|-)(\d{1,4})`)
	reNormalizedHua                 = regexp.MustCompile(`(\d{1,4})話`)
	reCustomLocationStrongJoiner    = regexp.MustCompile(`^\s*(?:\+|&|~|,|/|\||、|·|・|至|到|(?i:\bto\b))\s*(?:[Ee][Pp]?|第)?(\d+|[一二三四五六七八九十百千]+)(?:话|話|集)?`)
	reCustomLocationHyphenJoiner    = regexp.MustCompile(`^\s*[-_]\s*(?:[Ee][Pp]?|第)?(\d+|[一二三四五六七八九十百千]+)(?:话|話|集)?`)
	reFractionalEpisodeSuffix       = regexp.MustCompile(`^\.(\d+)`)
	reNonEpisodeTechSuffix          = regexp.MustCompile(`(?i)^(?:[pPiIkK]|-?bit|fps|x264|x265|hevc|avc)(?:[^a-zA-Z0-9]|$)`)
)

func foldFullwidth(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0xFF01 && r <= 0xFF5E {
			return r - 0xFEE0
		}
		if r == 0x3000 {
			return ' '
		}
		if r == 0x301C {
			return '~'
		}
		return r
	}, s)
}

func decodeDigitRune(r rune) (byte, bool) {
	if r >= '0' && r <= '9' {
		return byte(r), true
	}
	if r >= '０' && r <= '９' {
		return byte(r - '０' + '0'), true
	}
	return 0, false
}

func readPrecedingDigits(s string) string {
	var digits []byte
	for len(s) > 0 {
		r, size := utf8.DecodeLastRuneInString(s)
		d, ok := decodeDigitRune(r)
		if !ok {
			break
		}
		digits = append(digits, d)
		s = s[:len(s)-size]
	}
	slices.Reverse(digits)
	return string(digits)
}

func isPrecededByFractionalDot(s string, pos int) bool {
	dot, dotSize := utf8.DecodeLastRuneInString(s[:pos])
	if dot != '.' && dot != '．' {
		return false
	}
	token := readPrecedingDigits(s[:pos-dotSize])
	if token == "" {
		return false
	}
	if num, err := strconv.Atoi(token); err == nil && isYearToken(token, num) {
		return false
	}
	return true
}

func hasFractionalChineseCounter(folded string) bool {
	for _, m := range reFractionalChineseCounter.FindAllStringSubmatchIndex(folded, -1) {
		if len(m) < 6 {
			continue
		}
		if !isValidEpisodePrefixBefore(folded, m[0]) {
			continue
		}
		intPart := folded[m[2]:m[3]]
		intNum, err := strconv.Atoi(intPart)
		if err != nil || isYearToken(intPart, intNum) {
			continue
		}
		return true
	}
	return false
}

func replaceCounterSkipDecimal(s string, re *regexp.Regexp) string {
	matches := re.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		if len(m) < 4 || isPrecededByFractionalDot(s, m[0]) {
			continue
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(s[m[2]:m[3]])
		b.WriteString("話")
		last = m[1]
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func normalizeChineseCounters(name string) string {
	n := reEpisodeWithPrefixHua.ReplaceAllString(name, "${1}話")
	n = replaceCounterSkipDecimal(n, reEpisodeNoPrefixHua)
	n = reEpisodeWithPrefixJi.ReplaceAllString(n, "${1}話")
	n = replaceCounterSkipDecimal(n, reEpisodeNoPrefixJi)
	return n
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isYearToken(token string, num int) bool {
	return len(token) == 4 && num >= 1900 && num <= 2099
}

func isValidEpisodePrefixBefore(s string, pos int) bool {
	if pos == 0 {
		return true
	}
	prev := s[pos-1]
	if isASCIIDigit(prev) {
		return false
	}
	if prev == '.' {
		return !isPrecededByFractionalDot(s, pos)
	}
	if isASCIILetter(prev) {
		start := pos - 1
		for start > 0 && isASCIILetter(s[start-1]) {
			start--
		}
		prefix := s[start:pos]
		return strings.EqualFold(prefix, "e") || strings.EqualFold(prefix, "ep")
	}
	return true
}

func isPrecededByYearSeparator(s string, pos int) bool {
	if pos < 5 {
		return false
	}
	sep := s[pos-1]
	if sep != '/' && sep != '-' {
		return false
	}
	yearToken := s[pos-5 : pos-1]
	num, err := strconv.Atoi(yearToken)
	return err == nil && isYearToken(yearToken, num)
}

func parsePositivePair(left, right string) (int, int, bool) {
	lNum, errL := strconv.Atoi(left)
	rNum, errR := strconv.Atoi(right)
	if errL != nil || errR != nil || lNum <= 0 || rNum <= 0 {
		return 0, 0, false
	}
	return lNum, rNum, true
}

func isAllowedJoinedBeforeHua(s string, leadPos int, lead, sep string, leadNum, tailNum int) bool {
	if isYearToken(lead, leadNum) {
		return false
	}
	if strings.TrimSpace(sep) == "-" {
		if sep != "-" && !strings.HasSuffix(s[:leadPos], "第") {
			return false
		}
		return (!isNonEpisodeNumericToken(lead, "") && leadNum < 1000) || tailNum == leadNum+1
	}
	return !isNonEpisodeNumericToken(lead, "") || tailNum == leadNum+1
}

func expandJoinedBeforeHuaOnce(s string) (string, bool) {
	matches := reJoinedLeadingEpisodeBeforeHua.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s, false
	}
	var b strings.Builder
	b.Grow(len(s) + len(matches)*len("話"))
	last := 0
	changed := false
	for _, m := range matches {
		if !isValidEpisodePrefixBefore(s, m[2]) || isPrecededByYearSeparator(s, m[2]) {
			continue
		}
		lead, sep, tail := s[m[2]:m[3]], s[m[4]:m[5]], s[m[6]:m[7]]
		leadNum, tailNum, ok := parsePositivePair(lead, tail)
		if !ok || !isAllowedJoinedBeforeHua(s, m[2], lead, sep, leadNum, tailNum) {
			continue
		}
		b.WriteString(s[last:m[3]])
		b.WriteString("話")
		b.WriteString(s[m[3]:m[1]])
		last = m[1]
		changed = true
	}
	if !changed {
		return s, false
	}
	b.WriteString(s[last:])
	return b.String(), true
}

func expandJoinedEpisodesBeforeHua(s string) string {
	for {
		next, changed := expandJoinedBeforeHuaOnce(s)
		if !changed {
			break
		}
		s = next
	}
	return reEpisodeWithPrefixTradHua.ReplaceAllString(s, "${1}話")
}

func hasValidJoinedBoundaries(normalized string, leftStart, rightEnd int) (string, bool) {
	if !isValidEpisodePrefixBefore(normalized, leftStart) || isPrecededByYearSeparator(normalized, leftStart) {
		return "", false
	}
	if rightEnd < len(normalized) && isASCIIDigit(normalized[rightEnd]) {
		return "", false
	}
	trailing := normalized[rightEnd:]
	if reNonEpisodeTechSuffix.MatchString(trailing) {
		return "", false
	}
	return trailing, true
}

func parseValidJoinedPair(normalized string, leftStart, leftEnd, rightStart, rightEnd int) (int, int, bool) {
	trailing, ok := hasValidJoinedBoundaries(normalized, leftStart, rightEnd)
	if !ok {
		return 0, 0, false
	}
	left, right := normalized[leftStart:leftEnd], normalized[rightStart:rightEnd]
	lEp, rEp, ok := parsePositivePair(left, right)
	if !ok || isYearToken(left, lEp) || isYearToken(right, rEp) {
		return 0, 0, false
	}
	if (isNonEpisodeNumericToken(left, "") || isNonEpisodeNumericToken(right, trailing)) && rEp != lEp+1 {
		return 0, 0, false
	}
	return lEp, rEp, true
}

func hasUnrecordedJoinedEpisode(normalized string, episodes []int) bool {
	if len(episodes) == 0 {
		return false
	}
	for offset := 0; offset < len(normalized); {
		m := reJoinedNumericPair.FindStringSubmatchIndex(normalized[offset:])
		if len(m) < 6 {
			break
		}
		leftStart, leftEnd := offset+m[2], offset+m[3]
		rightStart, rightEnd := offset+m[4], offset+m[5]
		offset = rightStart

		lEp, rEp, ok := parseValidJoinedPair(normalized, leftStart, leftEnd, rightStart, rightEnd)
		if ok && slices.Contains(episodes, lEp) != slices.Contains(episodes, rEp) {
			return true
		}
	}
	return false
}

func parserNames(name string) (raw, normalized string, fractional bool) {
	folded := foldFullwidth(name)
	if !strings.ContainsAny(name, "话話集") {
		return name, folded, false
	}
	raw = normalizeChineseCounters(name)
	normalized = raw
	if folded != name {
		normalized = normalizeChineseCounters(folded)
	}
	return raw, expandJoinedEpisodesBeforeHua(normalized), hasFractionalChineseCounter(folded)
}

func isConsecutiveEpisodes(episodes []int) bool {
	for i := 1; i < len(episodes); i++ {
		if episodes[i] != episodes[i-1]+1 {
			return false
		}
	}
	return true
}

func collectHuaEpisodes(normalized string, huaMatches [][]int) ([]int, bool) {
	episodes := make([]int, 0, len(huaMatches))
	ambiguous := false
	for _, loc := range huaMatches {
		if len(loc) < 4 {
			continue
		}
		if (loc[0] > 0 && isASCIIDigit(normalized[loc[0]-1])) || isPrecededByFractionalDot(normalized, loc[0]) {
			ambiguous = true
		}
		ep, err := strconv.Atoi(normalized[loc[2]:loc[3]])
		if err != nil || ep <= 0 {
			ambiguous = true
			continue
		}
		episodes = append(episodes, ep)
	}
	return episodes, ambiguous
}

func allMetaEpisodesIn(rawEpisodes []string, episodes []int) bool {
	for _, raw := range rawEpisodes {
		ep, err := strconv.Atoi(raw)
		if err != nil || !slices.Contains(episodes, ep) {
			return false
		}
	}
	return true
}

func (name parsedName) parseMultiHuaEpisodes(huaMatches [][]int) ([]int, bool, error) {
	episodes, ambiguous := collectHuaEpisodes(name.normalized, huaMatches)
	if len(episodes) == 0 {
		return nil, true, errors.New("不是有效的集数信息")
	}
	if !ambiguous && (!isConsecutiveEpisodes(episodes) ||
		!allMetaEpisodesIn(name.episodeNumbers, episodes) ||
		hasUnrecordedJoinedEpisode(name.normalized, episodes)) {
		ambiguous = true
	}
	return episodes, ambiguous, nil
}

func parseSingleAnitogoEpisode(raw, normalized string, huaMatches [][]int) ([]int, bool, error) {
	episode, err := strconv.Atoi(raw)
	if err != nil {
		return nil, false, errors.New("不是有效的集数信息")
	}
	episodes := []int{episode}
	ambiguous := hasUnrecordedJoinedEpisode(normalized, episodes)
	if !ambiguous && len(huaMatches) == 1 && isPrecededByFractionalDot(normalized, huaMatches[0][0]) {
		ambiguous = true
	}
	return episodes, ambiguous, nil
}

func parseMultiAnitogoEpisodes(rawEpisodes []string, normalized string) ([]int, bool, error) {
	episodes := make([]int, 0, len(rawEpisodes))
	ambiguous := false
	for _, raw := range rawEpisodes {
		ep, err := strconv.Atoi(raw)
		if err != nil || ep <= 0 {
			ambiguous = true
			continue
		}
		episodes = append(episodes, ep)
	}
	if len(episodes) == 0 {
		return nil, true, errors.New("不是有效的集数信息")
	}
	if !ambiguous && (!isConsecutiveEpisodes(episodes) || hasUnrecordedJoinedEpisode(normalized, episodes)) {
		ambiguous = true
	}
	return episodes, ambiguous, nil
}

func (name parsedName) defaultEpisodes() ([]int, bool, error) {
	huaMatches := reNormalizedHua.FindAllStringSubmatchIndex(name.normalized, -1)
	if len(huaMatches) >= 2 {
		return name.parseMultiHuaEpisodes(huaMatches)
	}
	switch len(name.episodeNumbers) {
	case 0:
		return nil, false, errors.New("无法识别集数信息")
	case 1:
		return parseSingleAnitogoEpisode(name.episodeNumbers[0], name.normalized, huaMatches)
	default:
		return parseMultiAnitogoEpisodes(name.episodeNumbers, name.normalized)
	}
}

func parseEpisodeToken(token string) (int, error) {
	if num, err := strconv.Atoi(token); err == nil {
		return num, nil
	}
	ep, err := utils.ChineseNumberToInt(token)
	if err != nil {
		return 0, fmt.Errorf("无效的集数信息(%s): %w", token, err)
	}
	return ep, nil
}

func isNonEpisodeNumericToken(token, trailing string) bool {
	num, err := strconv.Atoi(token)
	if err != nil {
		return false
	}
	if reNonEpisodeTechSuffix.MatchString(foldFullwidth(trailing)) {
		return true
	}
	switch num {
	case 480, 720, 1080, 2160:
		return true
	}
	if len(token) == 4 && num >= 1900 && num <= 2099 {
		return true
	}
	return false
}

func hasFractionalEpisodeSuffix(trailing string) bool {
	trailing = foldFullwidth(trailing)
	m := reFractionalEpisodeSuffix.FindStringSubmatchIndex(trailing)
	if len(m) < 4 {
		return false
	}
	digits := trailing[m[2]:m[3]]
	after := trailing[m[3]:]
	if isNonEpisodeNumericToken(digits, after) {
		return false
	}
	if digits == "264" || digits == "265" {
		return false
	}
	return true
}

func matchNextTrailingJoiner(rest string) []int {
	if m := reCustomLocationStrongJoiner.FindStringSubmatchIndex(rest); len(m) >= 4 {
		return m
	}
	if m := reCustomLocationHyphenJoiner.FindStringSubmatchIndex(rest); len(m) >= 4 {
		return m
	}
	return nil
}

func parseTrailingJoinedEpisodes(rest string) ([]int, bool) {
	rest = foldFullwidth(rest)
	var extra []int
	for rest != "" {
		m := matchNextTrailingJoiner(rest)
		if len(m) < 4 {
			break
		}
		token := rest[m[2]:m[3]]
		if isNonEpisodeNumericToken(token, rest[m[3]:]) {
			break
		}
		ep, err := parseEpisodeToken(token)
		if err != nil || ep <= 0 {
			return extra, true
		}
		extra = append(extra, ep)
		if hasFractionalEpisodeSuffix(rest[m[3]:]) {
			return extra, true
		}
		rest = rest[m[1]:]
	}
	return extra, false
}

func parseLocationToken(epStr string, acceptedCount int) (ep int, accepted bool, ambiguous bool, err error) {
	ep, err = parseEpisodeToken(epStr)
	if err != nil {
		if acceptedCount == 0 {
			return 0, false, false, err
		}
		return 0, false, true, nil
	}
	if acceptedCount > 0 && ep <= 0 {
		return 0, false, true, nil
	}
	return ep, true, false, nil
}

func evalLocationMatch(name string, loc []int, idx, acceptedCount int) (ep int, accepted bool, ambiguous bool, err error) {
	if len(loc) < 4 {
		return 0, false, false, nil
	}
	epStr := name[loc[2]:loc[3]]
	if idx > 0 && isNonEpisodeNumericToken(epStr, name[loc[3]:]) {
		return 0, false, false, nil
	}
	ep, accepted, ambiguous, err = parseLocationToken(epStr, acceptedCount)
	if err != nil || !accepted {
		return ep, accepted, ambiguous, err
	}
	return ep, true, hasFractionalEpisodeSuffix(name[loc[3]:]), nil
}

func collectLocationEpisodes(name string, matches [][]int) ([]int, [][]int, bool, error) {
	episodes := make([]int, 0, len(matches))
	acceptedMatches := make([][]int, 0, len(matches))
	ambiguous := false
	for i, loc := range matches {
		ep, accepted, matchAmbiguous, err := evalLocationMatch(name, loc, i, len(episodes))
		if err != nil {
			return nil, nil, false, err
		}
		if matchAmbiguous {
			ambiguous = true
		}
		if accepted {
			episodes = append(episodes, ep)
			acceptedMatches = append(acceptedMatches, loc)
		}
	}
	return episodes, acceptedMatches, ambiguous, nil
}

func collectTrailingLocationEpisodes(name string, last []int) ([]int, bool) {
	extra, extraAmbiguous := parseTrailingJoinedEpisodes(name[last[3]:])
	if len(extra) == 0 && !extraAmbiguous && last[1] != last[3] {
		extra, extraAmbiguous = parseTrailingJoinedEpisodes(name[last[1]:])
	}
	return extra, extraAmbiguous
}

func (p *parser) parseEpisodesWithLocation(name string, location string) ([]int, bool, error) {
	pattern := regexp.QuoteMeta(location)
	pattern = strings.ReplaceAll(pattern, `\{ep\}`, `(\d+|[一二三四五六七八九十百千]+)`)

	matches := regexp.MustCompile(pattern).FindAllStringSubmatchIndex(name, -1)
	if len(matches) == 0 || len(matches[0]) < 4 {
		return nil, false, errors.New("无法从文件名中解析出集数信息")
	}

	episodes, acceptedMatches, ambiguous, err := collectLocationEpisodes(name, matches)
	if err != nil {
		return nil, false, err
	}
	if len(episodes) == 0 {
		return nil, false, errors.New("无法从文件名中解析出集数信息")
	}

	extra, extraAmbiguous := collectTrailingLocationEpisodes(name, acceptedMatches[len(acceptedMatches)-1])
	ambiguous = ambiguous || extraAmbiguous
	episodes = append(episodes, extra...)

	if !ambiguous && len(episodes) > 1 && !isConsecutiveEpisodes(episodes) {
		ambiguous = true
	}
	return episodes, ambiguous, nil
}
