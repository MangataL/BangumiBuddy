package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

type previewSubtitleInput struct {
	magnetTaskInput
	SubtitlePath      string   `json:"subtitlePath,omitempty" jsonschema:"服务器上的字幕文件或目录，与 subtitleFileNames 二选一"`
	SubtitleFileNames []string `json:"subtitleFileNames,omitempty" jsonschema:"待上传的字幕文件名列表（仅文件名，不含路径），与 subtitlePath 二选一"`
	DstPath           string   `json:"dstPath,omitempty" jsonschema:"种子内的媒体文件或目录路径，省略时选择根目录"`
	EpisodeLocation   string   `json:"episodeLocation,omitempty" jsonschema:"用于解析集数的位置规则"`
	EpisodeOffset     *int     `json:"episodeOffset,omitempty" jsonschema:"字幕集数偏移量"`
	Season            *int     `json:"season,omitempty" jsonschema:"目标剧集季度"`
	ExtensionLevel    *int     `json:"extensionLevel,omitempty" jsonschema:"保留字幕文件名的扩展名层数，省略时全部保留"`
}

func (in previewSubtitleInput) matches(ctx context.Context, m magnet.Interface) (magnet.PreviewAddSubtitlesResp, error) {
	hasPath := strings.TrimSpace(in.SubtitlePath) != ""
	hasNames := len(in.SubtitleFileNames) > 0
	if strings.TrimSpace(in.TaskID) == "" || hasPath == hasNames {
		return magnet.PreviewAddSubtitlesResp{}, errors.New("需提供磁力任务 ID，并在 subtitlePath 与 subtitleFileNames 中二选一")
	}
	return m.PreviewAddSubtitles(ctx, magnet.PreviewAddSubtitlesReq{
		TaskID: in.TaskID, SubtitlePath: in.SubtitlePath, SubtitleFileNames: in.SubtitleFileNames, DstPath: in.DstPath,
		EpisodeLocation: in.EpisodeLocation, EpisodeOffset: in.EpisodeOffset,
		Season: in.Season, ExtensionLevel: in.ExtensionLevel,
	})
}

type attachSubtitlesInput struct {
	previewSubtitleInput
	SubtitleFiles    map[string]string `json:"subtitleFiles" jsonschema:"从相同任务和匹配参数的预览中选取源字幕与目标路径"`
	PreserveOriginal *bool             `json:"preserveOriginal,omitempty" jsonschema:"默认 true，复制字幕并保留源文件。设为 false 会移动并可能删除源文件"`
}

type scrapeTasksOutput struct {
	Tasks []scrape.MetadataCheckTask `json:"tasks"`
}

type scrapeTaskInput struct {
	ID uint `json:"id" jsonschema:"刮削任务 ID"`
}

type fontsOutput struct {
	Fonts []subtitle.Font `json:"fonts"`
}

func mediaResult[T any](out T, err error, failure string) (T, error) {
	if err != nil {
		var zero T
		return zero, errors.New(failure)
	}
	return out, nil
}

func registerMedia(c *catalog, d Dependencies) {
	registerDownloadTools(c, d.Web, d.Magnet)
	registerWashTools(c, d.Washer)

	addTool(c, mcpoauth.LibraryRead, "preview_subtitle_matches", "预览字幕与磁力任务媒体文件的匹配结果及目标路径。", readOnly,
		func(ctx context.Context, in previewSubtitleInput) (magnet.PreviewAddSubtitlesResp, error) {
			result, err := in.matches(ctx, d.Magnet)
			if err != nil {
				return magnet.PreviewAddSubtitlesResp{}, errors.New("预览字幕匹配失败")
			}
			out := magnet.PreviewAddSubtitlesResp{SubtileFiles: make(map[string]magnet.AddSubtitlesResult, len(result.SubtileFiles))}
			for name, match := range result.SubtileFiles {
				if match.Error != "" {
					match.Error = "字幕匹配失败"
				}
				out.SubtileFiles[name] = match
			}
			return out, nil
		})

	addTool(c, mcpoauth.LibraryWrite, "attach_subtitles", "按同一任务的预览结果复制选中的字幕，目标路径已有文件时可能覆盖。preserveOriginal 为 false 时会移动字幕并可能删除源文件。", destructive,
		func(ctx context.Context, in attachSubtitlesInput) (magnet.AddSubtitlesResp, error) {
			if len(in.SubtitleFiles) == 0 {
				return magnet.AddSubtitlesResp{}, errors.New("需提供至少一组源字幕和目标路径")
			}
			if strings.TrimSpace(in.SubtitlePath) == "" || len(in.SubtitleFileNames) > 0 {
				return magnet.AddSubtitlesResp{}, errors.New("attach_subtitles 仅支持服务器目录 subtitlePath；上传字幕请使用 upload_subtitles")
			}
			preview, err := in.matches(ctx, d.Magnet)
			if err != nil {
				return magnet.AddSubtitlesResp{}, errors.New("无法重新匹配任务字幕")
			}
			// Recheck the selected pairs before writing. The client may choose
			// a subset of the preview, while the task determines the destinations.
			targets := make(map[string]bool, len(in.SubtitleFiles))
			for src, dst := range in.SubtitleFiles {
				match, ok := preview.SubtileFiles[src]
				if !ok || match.Error != "" || dst != match.TargetPath || !utils.IsSubtitleFile(src) || !utils.IsSubtitleFile(dst) || filepath.Clean(src) == filepath.Clean(dst) {
					return magnet.AddSubtitlesResp{}, errors.New("路径未匹配当前任务，请重新预览字幕")
				}
				if _, selectedSource := in.SubtitleFiles[dst]; selectedSource || targets[filepath.Clean(dst)] {
					return magnet.AddSubtitlesResp{}, errors.New("每个目标路径只能对应一个源字幕，且不能覆盖其他选中的源字幕")
				}
				targets[filepath.Clean(dst)] = true
				source, err := os.Lstat(src)
				if err != nil || !source.Mode().IsRegular() {
					return magnet.AddSubtitlesResp{}, errors.New("源字幕必须是普通文件")
				}
				target, err := os.Lstat(dst)
				if err == nil && (!target.Mode().IsRegular() || os.SameFile(source, target)) || err != nil && !os.IsNotExist(err) {
					return magnet.AddSubtitlesResp{}, errors.New("目标字幕路径不可写或指向源文件")
				}
			}
			preserve := in.PreserveOriginal == nil || *in.PreserveOriginal
			result := d.Magnet.AddSubtitles(ctx, magnet.AddSubtitlesReq{
				SubtitleFiles: in.SubtitleFiles, PreserveOriginal: preserve,
			})
			out := magnet.AddSubtitlesResp{
				SuccessCount: result.SuccessCount, FailedDetails: make(map[string]string, len(result.FailedDetails)),
			}
			for name := range result.FailedDetails {
				out.FailedDetails[name] = "添加字幕失败"
			}
			return out, nil
		})

	registerUploadSubtitlesTool(c, d)

	addTool(c, mcpoauth.LibraryRead, "list_scrape_tasks", "列出待补全媒体元数据的刮削任务。", readOnly,
		func(ctx context.Context, _ empty) (scrapeTasksOutput, error) {
			tasks, err := d.Scraper.ListTasks(ctx)
			return mediaResult(scrapeTasksOutput{Tasks: append([]scrape.MetadataCheckTask{}, tasks...)}, err, "读取刮削任务列表失败")
		})

	addTool(c, mcpoauth.LibraryWrite, "run_scrape_task", "立即执行指定刮削任务并写入补全的媒体元数据。", write,
		func(ctx context.Context, in scrapeTaskInput) (empty, error) {
			if in.ID == 0 {
				return empty{}, errors.New("需提供有效的刮削任务 ID")
			}
			return mediaResult(empty{}, d.Scraper.TriggerScrape(ctx, in.ID), "执行刮削任务失败")
		})

	addTool(c, mcpoauth.LibraryWrite, "run_all_scrape_tasks", "立即执行全部待处理刮削任务并写入补全的媒体元数据。", write,
		func(ctx context.Context, _ empty) (empty, error) {
			return mediaResult(empty{}, d.Scraper.TriggerScrapeAll(ctx), "执行全部刮削任务失败")
		})

	addTool(c, mcpoauth.LibraryRead, "list_fonts", "分页列出字幕字体索引中的字体。", readOnly,
		func(ctx context.Context, in mediaPage) (fontsOutput, error) {
			page, size, err := in.values()
			if err != nil {
				return fontsOutput{}, err
			}
			fonts, err := d.SubtitleOperator.ListFonts(ctx, subtitle.ListFontsReq{Page: page, PageSize: size})
			return mediaResult(fontsOutput{Fonts: append([]subtitle.Font{}, fonts...)}, err, "读取字体列表失败")
		})

	addTool(c, mcpoauth.LibraryRead, "get_font_index_stats", "查询字幕字体索引的条目数、初始化状态及是否需要重建。", readOnly,
		func(ctx context.Context, _ empty) (subtitle.FontMetaSetStats, error) {
			stats, err := d.SubtitleOperator.GetFontMetaSetStats(ctx)
			return mediaResult(stats, err, "读取字体索引统计失败")
		})

	addTool(c, mcpoauth.LibraryWrite, "rebuild_font_index", "扫描字体目录并重建字幕字体索引。", write,
		func(ctx context.Context, _ empty) (empty, error) {
			return mediaResult(empty{}, d.SubtitleOperator.InitFontMetaSet(ctx), "重建字体索引失败")
		})
}
