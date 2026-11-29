package episode

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

type SeasonKey struct {
	Name   string
	Season int
}

type ParsedTorrentFile struct {
	FileName          string
	OriginPath        string
	Season            int
	HasExplicitSeason bool
	Episode           int
	Episodes          []int
	AmbiguousEpisodes bool
	FromTorrentName   bool
}

func (p ParsedTorrentFile) AllEpisodes() []int {
	if len(p.Episodes) > 0 {
		return p.Episodes
	}
	if p.Episode > 0 {
		return []int{p.Episode}
	}
	return nil
}

var (
	collectionRegex    = regexp.MustCompile(`\d+-\d+`)
	reDirSeasonLatin   = regexp.MustCompile(`(?i)(?:season[\s._-]*|s)(\d{1,2})`)
	reDirSeasonChinese = regexp.MustCompile(`第(\d{1,2}|[一二三四五六七八九十]+)季`)
	reDirSeasonOrdinal = regexp.MustCompile(`(?i)(\d{1,2})(?:st|nd|rd|th)[\s._-]+season`)
)

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

type seasonAccumulator struct {
	season int
	found  bool
}

func (a *seasonAccumulator) record(s int) bool {
	if !a.found {
		a.season = s
		a.found = true
		return true
	}
	return a.season == s
}

func isLatinSeasonBoundary(seg string, start, end int) bool {
	if start > 0 && isASCIIAlphaNum(seg[start-1]) {
		return false
	}
	if end >= len(seg) || !isASCIIAlphaNum(seg[end]) {
		return true
	}
	next := seg[end]
	return (next == 'e' || next == 'E') && end+1 < len(seg) && isASCIIDigit(seg[end+1])
}

func extractLatinSeasons(seg string, acc *seasonAccumulator) bool {
	for _, loc := range reDirSeasonLatin.FindAllStringSubmatchIndex(seg, -1) {
		if len(loc) < 4 || !isLatinSeasonBoundary(seg, loc[0], loc[1]) {
			continue
		}
		s, err := strconv.Atoi(seg[loc[2]:loc[3]])
		if err == nil && !acc.record(s) {
			return false
		}
	}
	return true
}

func extractChineseSeasons(seg string, acc *seasonAccumulator) bool {
	for _, m := range reDirSeasonChinese.FindAllStringSubmatch(seg, -1) {
		if len(m) < 2 {
			continue
		}
		s, err := strconv.Atoi(m[1])
		if err != nil {
			s, err = utils.ChineseNumberToInt(m[1])
		}
		if err == nil && !acc.record(s) {
			return false
		}
	}
	return true
}

func isWordBoundary(seg string, start, end int) bool {
	if start > 0 && isASCIIAlphaNum(seg[start-1]) {
		return false
	}
	return end >= len(seg) || !isASCIIAlphaNum(seg[end])
}

func extractOrdinalSeasons(seg string, acc *seasonAccumulator) bool {
	for _, loc := range reDirSeasonOrdinal.FindAllStringSubmatchIndex(seg, -1) {
		if len(loc) < 4 || !isWordBoundary(seg, loc[0], loc[1]) {
			continue
		}
		s, err := strconv.Atoi(seg[loc[2]:loc[3]])
		if err == nil && !acc.record(s) {
			return false
		}
	}
	return true
}

func extractSegmentSeasons(seg string, acc *seasonAccumulator) bool {
	if seg == "" || seg == "." || seg == ".." {
		return true
	}
	return extractLatinSeasons(seg, acc) &&
		extractChineseSeasons(seg, acc) &&
		extractOrdinalSeasons(seg, acc)
}

func ExtractSeasonFromDir(relPath string) (int, bool, bool) {
	dir := filepath.ToSlash(filepath.Dir(relPath))
	if dir == "" || dir == "." || dir == "/" {
		return 0, false, false
	}

	var acc seasonAccumulator
	for _, seg := range strings.Split(dir, "/") {
		if !extractSegmentSeasons(seg, &acc) {
			return 0, false, true
		}
	}

	return acc.season, acc.found, false
}

func MakeNewFileID(bangumiName string, season, episode int) string {
	return fmt.Sprintf("%s/%s/%s", bangumiName, strconv.Itoa(season), strconv.Itoa(episode))
}

func ReleaseGroupKey(sub subscriber.Bangumi) string {
	if sub.ReleaseGroup != "" {
		return sub.ReleaseGroup
	}
	return sub.SubscriptionID
}

func IsCollection(torrentName string) bool {
	if utils.IsMediaFile(torrentName) {
		return false
	}
	return collectionRegex.MatchString(torrentName)
}

func mergeDirSeason(fileName string, pf *ParsedTorrentFile) {
	dirSeason, hasDirSeason, dirAmbiguous := ExtractSeasonFromDir(fileName)
	if dirAmbiguous {
		pf.AmbiguousEpisodes = true
		return
	}
	if !hasDirSeason {
		return
	}
	if !pf.HasExplicitSeason {
		pf.Season = dirSeason
		pf.HasExplicitSeason = true
	} else if pf.Season != dirSeason {
		pf.AmbiguousEpisodes = true
	}
}

func parseSingleMediaFile(
	ctx context.Context,
	parser bangumifile.Parser,
	bangumi subscriber.Bangumi,
	torrentPath, fileName string,
) ParsedTorrentFile {
	pf := ParsedTorrentFile{
		FileName:   fileName,
		OriginPath: filepath.Clean(filepath.Join(torrentPath, fileName)),
	}
	bf, err := parser.Parse(ctx, fileName,
		bangumifile.WithEpisodeLocation(bangumi.EpisodeLocation),
		bangumifile.WithEpisodeOffset(bangumi.EpisodeOffset),
	)
	if err == nil {
		pf.Season = bf.Season
		pf.HasExplicitSeason = bf.HasExplicitSeason
		if bf.Episode > 0 {
			pf.Episode = bf.Episode
		}
		if len(bf.Episodes) > 0 {
			pf.Episodes = bf.Episodes
		} else if pf.Episode > 0 {
			pf.Episodes = []int{pf.Episode}
		}
		pf.AmbiguousEpisodes = bf.AmbiguousEpisodes
	}
	mergeDirSeason(fileName, &pf)
	return pf
}

func parseTorrentNameFallback(
	ctx context.Context,
	parser bangumifile.Parser,
	bangumi subscriber.Bangumi,
	torrent downloader.Torrent,
) []ParsedTorrentFile {
	if torrent.Name == "" || IsCollection(torrent.Name) {
		return nil
	}
	bf, err := parser.Parse(ctx, torrent.Name,
		bangumifile.WithEpisodeLocation(bangumi.EpisodeLocation),
		bangumifile.WithEpisodeOffset(bangumi.EpisodeOffset),
	)
	if err != nil || bf.Episode <= 0 {
		return nil
	}
	eps := bf.Episodes
	if len(eps) == 0 {
		eps = []int{bf.Episode}
	}
	return []ParsedTorrentFile{
		{
			FileName:          torrent.Name,
			OriginPath:        filepath.Clean(filepath.Join(torrent.Path, torrent.Name)),
			Season:            bf.Season,
			HasExplicitSeason: bf.HasExplicitSeason,
			Episode:           bf.Episode,
			Episodes:          eps,
			AmbiguousEpisodes: bf.AmbiguousEpisodes,
			FromTorrentName:   true,
		},
	}
}

func ParseTorrentMediaFiles(
	ctx context.Context,
	parser bangumifile.Parser,
	bangumi subscriber.Bangumi,
	torrent downloader.Torrent,
) ([]ParsedTorrentFile, int) {
	if parser == nil {
		return nil, 0
	}

	var files []ParsedTorrentFile
	mediaFileCount := 0
	for _, fileName := range torrent.FileNames {
		if fileName == "" || !utils.IsMediaFile(fileName) {
			continue
		}
		mediaFileCount++
		files = append(files, parseSingleMediaFile(ctx, parser, bangumi, torrent.Path, fileName))
	}

	if mediaFileCount > 0 {
		return files, mediaFileCount
	}
	return parseTorrentNameFallback(ctx, parser, bangumi, torrent), 0
}

func BuildTransferIndexes(files []transfer.FileTransferred) (byOrigin, byNewFileID map[string]transfer.FileTransferred) {
	byOrigin = make(map[string]transfer.FileTransferred, len(files))
	byNewFileID = make(map[string]transfer.FileTransferred, len(files))
	for _, tf := range files {
		if tf.OriginFile != "" {
			byOrigin[filepath.Clean(tf.OriginFile)] = tf
		}
		if tf.NewFileID != "" {
			byNewFileID[tf.NewFileID] = tf
		}
	}
	return byOrigin, byNewFileID
}
