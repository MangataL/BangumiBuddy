package anito

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
)

func TestAntiParser_Parse(t *testing.T) {
	testCases := []struct {
		name     string
		fileName string
		opts     []bangumifile.ParserOption
		want     bangumifile.BangumiFile
		wantErr  assert.ErrorAssertionFunc
	}{
		{
			name:     "目录本身包含集数信息",
			fileName: "[LoliHouse] Food Court de, Mata Ashita. [01-06][WebRip 1080p HEVC-10bit AAC]/[LoliHouse] Food Court de, Mata Ashita. - 02 [WebRip 1080p HEVC-10bit AAC SRTx2].mkv",
			want: bangumifile.BangumiFile{
				Season:       1,
				Episode:      2,
				Episodes:     []int{2},
				AnimeTitle:   "Food Court de, Mata Ashita.",
				ReleaseGroup: "LoliHouse",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "基础解析 - 带有季数信息",
			fileName: "[Group] My Anime S02E05 [1080p].mkv",
			want: bangumifile.BangumiFile{
				Season:            2,
				HasExplicitSeason: true,
				Episode:           5,
				Episodes:          []int{5},
				AnimeTitle:        "My Anime",
				ReleaseGroup:      "Group",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 中文数字",
			fileName: "[Group] My Anime.01 第十二话 [1080p].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}话")},
			want: bangumifile.BangumiFile{
				Season:       1,
				Episode:      12,
				Episodes:     []int{12},
				AnimeTitle:   "My Anime",
				ReleaseGroup: "Group",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "简体中文集数默认解析",
			fileName: "[Group] My Anime - 第08话 [1080p].mkv",
			want: bangumifile.BangumiFile{
				Season:       1,
				Episode:      8,
				Episodes:     []int{8},
				AnimeTitle:   "My Anime",
				ReleaseGroup: "Group",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "带有集数偏移 (EpisodeOffset)",
			fileName: "[Group] My Anime - 01 [1080p].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeOffset(12)},
			want: bangumifile.BangumiFile{
				Season:       1,
				Episode:      13,
				Episodes:     []int{13},
				AnimeTitle:   "My Anime",
				ReleaseGroup: "Group",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "忽略无法识别的集数 (IgnoreValidateEpisode)",
			fileName: "[Group] My Anime - 特别篇 [1080p].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.IgnoreValidateEpisode()},
			want: bangumifile.BangumiFile{
				Season:       1,
				Episode:      0,
				AnimeTitle:   "My Anime - 特别篇",
				ReleaseGroup: "Group",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "无法识别集数且未忽略 (默认行为)",
			fileName: "[Group] My Anime - 特别篇 [1080p].mkv",
			want:     bangumifile.BangumiFile{},
			wantErr:  assert.Error,
		},
		{
			name:     "自定义位置匹配失败",
			fileName: "[Group] My Anime - 01 [1080p].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}话")},
			want:     bangumifile.BangumiFile{},
			wantErr:  assert.Error,
		},
		{
			name:     "保留原始文件名",
			fileName: "[LoliHouse] 为美好的世界献上祝福！3 / Kono Subarashii Sekai ni Shukufuku wo! S3 - 10 [WebRip 1080p HEVC-10bit AAC][简繁内封字幕]",
			opts:     []bangumifile.ParserOption{bangumifile.PreserveOriginName()},
			want: bangumifile.BangumiFile{
				Season:            3,
				HasExplicitSeason: true,
				Episode:           10,
				Episodes:          []int{10},
				AnimeTitle:        "为美好的世界献上祝福！3 / Kono Subarashii Sekai ni Shukufuku wo!",
				ReleaseGroup:      "LoliHouse",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "多集单文件 - 加号分隔",
			fileName: "[LoliHouse] Frieren - 01+02 [1080p].mkv",
			want: bangumifile.BangumiFile{
				Season:       1,
				Episode:      1,
				Episodes:     []int{1, 2},
				AnimeTitle:   "Frieren",
				ReleaseGroup: "LoliHouse",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "多集单文件 - 连字符分隔",
			fileName: "[LoliHouse] Frieren - 01-02 [1080p].mkv",
			want: bangumifile.BangumiFile{
				Season:       1,
				Episode:      1,
				Episodes:     []int{1, 2},
				AnimeTitle:   "Frieren",
				ReleaseGroup: "LoliHouse",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "多集单文件 - 带集数偏移",
			fileName: "[LoliHouse] Frieren - 01~02 [1080p].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeOffset(12)},
			want: bangumifile.BangumiFile{
				Season:       1,
				Episode:      13,
				Episodes:     []int{13, 14},
				AnimeTitle:   "Frieren",
				ReleaseGroup: "LoliHouse",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "多集单文件 - S01E01-E02",
			fileName: "[LoliHouse] Frieren S01E01-E02 [1080p].mkv",
			want: bangumifile.BangumiFile{
				Season:            1,
				HasExplicitSeason: true,
				Episode:           1,
				Episodes:          []int{1, 2},
				AnimeTitle:        "Frieren",
				ReleaseGroup:      "LoliHouse",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "多集范围存在跳号标记为歧义",
			fileName: "[LoliHouse] Frieren - 01-04 [1080p].mkv",
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 4},
				AmbiguousEpisodes: true,
				AnimeTitle:        "Frieren",
				ReleaseGroup:      "LoliHouse",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 中文数字多集加号分隔",
			fileName: "Show 第十二集+第十三集.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}集")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 中文数字尾部省略前缀多集",
			fileName: "Show 第十二集+十三集.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}集")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 多集加号分隔",
			fileName: "Show - 01+02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 多集连字符分隔",
			fileName: "Show - 01-02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 多集下划线分隔",
			fileName: "Show - 01_02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 多集范围跳号标记为歧义",
			fileName: "Show - 01-04.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 4},
				AmbiguousEpisodes: true,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 多集偏移应用于全部集数",
			fileName: "Show - 01+02.mkv",
			opts: []bangumifile.ParserOption{
				bangumifile.WithEpisodeLocation("- {ep}"),
				bangumifile.WithEpisodeOffset(12),
			},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           13,
				Episodes:          []int{13, 14},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 单集无歧义",
			fileName: "Show - 01.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 连字符分辨率不误判为多集",
			fileName: "Show - 01 - 1080p.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 连字符年份不误判为多集",
			fileName: "Show - 01 - 2024.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 单集带分辨率标签无歧义",
			fileName: "Show - 01 [1080p].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - anitogo识别连续多集与定位一致时采纳",
			fileName: "Show - 01 [01+02].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show - 01",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - anitogo多集与定位冲突标记为歧义",
			fileName: "Show - 03 [01+02].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           3,
				Episodes:          []int{3},
				AmbiguousEpisodes: true,
				AnimeTitle:        "Show - 03",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 中文顿号连接多集",
			fileName: "Show 第十二集、十三集.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}集")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 中文逗号连接多集",
			fileName: "Show - 01，02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 斜杠连接多集",
			fileName: "Show - 01/02.mkv",
			opts: []bangumifile.ParserOption{
				bangumifile.PreserveOriginName(),
				bangumifile.WithEpisodeLocation("- {ep}"),
			},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角加号连接多集",
			fileName: "Show - 01＋02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角与号连接多集",
			fileName: "Show - 01＆02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角波浪号连接多集",
			fileName: "Show - 01～02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角连字符连接多集",
			fileName: "Show - 01－02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角连字符分辨率不误判为多集",
			fileName: "Show - 01－1080p.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show - 01－",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 小数集数标记为歧义",
			fileName: "Show - 01.5.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: true,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 连接尾集带小数标记为歧义",
			fileName: "Show - 01+02.5.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: true,
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 点分1080p不误判为小数集数",
			fileName: "Show - 01.1080p.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 点分264编码不误判为小数集数",
			fileName: "Show - 01.264.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 点分265编码不误判为小数集数",
			fileName: "Show - 01.265.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角斜杠连接中文多集",
			fileName: "Show 第十二集／十三集.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}集")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角小数点集数标记为歧义",
			fileName: "Show - 01．5.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: true,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角小数点与全角数字标记为歧义",
			fileName: "Show - 01．５.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: true,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角空格与全角加号连接多集",
			fileName: "Show - 01　＋　02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角竖线连接多集",
			fileName: "Show - 01｜02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 中点符号连接多集",
			fileName: "Show - 01・02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 拉丁中点连接多集",
			fileName: "Show - 01·02.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角点分1080p不误判为小数集数",
			fileName: "Show - 01．１０８０ｐ.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "默认解析 - 全角斜杠中文多集",
			fileName: "Show 第12集／13集.mkv",
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "默认解析 - 半角斜杠中文多集",
			fileName: "Show 12集/13集.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.PreserveOriginName()},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "默认解析 - 加号中文多集",
			fileName: "Show 第12话+第13话.mkv",
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "默认解析 - 全角数字与全角斜杠中文多集",
			fileName: "Show 第１２集／１３集.mkv",
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "默认解析 - 中文多集跳号标记为歧义",
			fileName: "Show 第12集／14集.mkv",
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 14},
				AmbiguousEpisodes: true,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "默认解析 - 全角加号连接多集",
			fileName: "Show - 01＋02.mkv",
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "默认解析 - 全角波浪号连接多集",
			fileName: "Show - 01～02.mkv",
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1, 2},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 全角斜杠阿拉伯数字中文多集",
			fileName: "Show 第12集／13集.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}集")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 半角斜杠阿拉伯数字中文多集",
			fileName: "Show 12集/13集.mkv",
			opts: []bangumifile.ParserOption{
				bangumifile.PreserveOriginName(),
				bangumifile.WithEpisodeLocation("{ep}集"),
			},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 加号阿拉伯数字中文多集",
			fileName: "Show 第12话+第13话.mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}话")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 括号内中文多集与定位一致时采纳",
			fileName: "Show - 12 [第12集／13集].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           12,
				Episodes:          []int{12, 13},
				AmbiguousEpisodes: false,
				AnimeTitle:        "Show - 12",
			},
			wantErr: assert.NoError,
		},
		{
			name:     "自定义集数位置 - 括号内中文多集与定位冲突标记为歧义",
			fileName: "Show - 01 [第12集／13集].mkv",
			opts:     []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			want: bangumifile.BangumiFile{
				Season:            1,
				Episode:           1,
				Episodes:          []int{1},
				AmbiguousEpisodes: true,
				AnimeTitle:        "Show - 01",
			},
			wantErr: assert.NoError,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			parser := NewParser()

			got, err := parser.Parse(context.Background(), tc.fileName, tc.opts...)

			tc.wantErr(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestAntiParser_parseEpisodesWithLocation(t *testing.T) {
	testCases := []struct {
		name          string
		fileName      string
		location      string
		want          []int
		wantAmbiguous bool
		wantErr       assert.ErrorAssertionFunc
	}{
		{
			name:     "标准数字",
			fileName: "My Anime - 05.mkv",
			location: " - {ep}.",
			want:     []int{5},
			wantErr:  assert.NoError,
		},
		{
			name:     "中文数字 - 单个",
			fileName: "My Anime 第五话.mkv",
			location: "第{ep}话",
			want:     []int{5},
			wantErr:  assert.NoError,
		},
		{
			name:     "中文数字 - 十二",
			fileName: "My Anime 第十二话.mkv",
			location: "第{ep}话",
			want:     []int{12},
			wantErr:  assert.NoError,
		},
		{
			name:     "中文数字 - 双集",
			fileName: "Show 第十二集+第十三集.mkv",
			location: "第{ep}集",
			want:     []int{12, 13},
			wantErr:  assert.NoError,
		},
		{
			name:     "带括号的定位符",
			fileName: "[Group] My Anime [08].mkv",
			location: "[{ep}]",
			want:     []int{8},
			wantErr:  assert.NoError,
		},
		{
			name:     "多处数字匹配 - 取定位符处",
			fileName: "[2023] My Anime - 12 [1080p].mkv",
			location: " - {ep} [",
			want:     []int{12},
			wantErr:  assert.NoError,
		},
		{
			name:          "范围跳号标记歧义",
			fileName:      "Show - 01~04.mkv",
			location:      "- {ep}",
			want:          []int{1, 4},
			wantAmbiguous: true,
			wantErr:       assert.NoError,
		},
		{
			name:     "匹配失败 - 格式不符",
			fileName: "My Anime - 01.mkv",
			location: "第{ep}话",
			wantErr:  assert.Error,
		},
		{
			name:     "匹配失败 - 无数字",
			fileName: "My Anime 第话.mkv",
			location: "第{ep}话",
			wantErr:  assert.Error,
		},
	}

	p := &parser{}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, ambiguous, err := p.parseEpisodesWithLocation(tc.fileName, tc.location)

			tc.wantErr(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantAmbiguous, ambiguous)
		})
	}
}

func TestAntiParser_ParseJoinedEpisodesBeforeChineseCounter(t *testing.T) {
	testCases := []struct {
		name          string
		fileName      string
		opts          []bangumifile.ParserOption
		wantSeason    int
		wantExplicit  bool
		wantEpisode   int
		wantEpisodes  []int
		wantAmbiguous bool
	}{
		{
			name:          "fullwidth tilde before 集",
			fileName:      "Show 12～13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "wave dash before 集",
			fileName:      "Show 12〜13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "non-consecutive fullwidth tilde before 集 is ambiguous",
			fileName:      "Show 12～15集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 15},
			wantAmbiguous: true,
		},
		{
			name:          "chained plus joiner before 集",
			fileName:      "Show 12+13+14集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13, 14},
			wantAmbiguous: false,
		},
		{
			name:          "prefix 第 with fullwidth tilde before 集",
			fileName:      "Show 第12～13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "hyphen joiner without space before 集",
			fileName:      "Show 12-13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "ideographic comma joiner before 集",
			fileName:      "Show 12、13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "comma joiner before 集",
			fileName:      "Show 12,13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "ampersand joiner before 集",
			fileName:      "Show 12&13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "pipe joiner before 集",
			fileName:      "Show 12|13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "middle dot joiners before 集",
			fileName:      "Show 12・13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "latin middle dot joiner before 话",
			fileName:      "Show 12·13话.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "fullwidth slash joiner before 集",
			fileName:      "Show 12／13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "traditional 話 with tilde joiner",
			fileName:      "Show 12~13話.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "year before spaced hyphen is ignored",
			fileName:      "Show 2024 - 13集.mkv",
			wantSeason:    1,
			wantEpisode:   13,
			wantEpisodes:  []int{13},
			wantAmbiguous: false,
		},
		{
			name:          "resolution 1080p before spaced hyphen is ignored",
			fileName:      "Show 1080p - 13集.mkv",
			wantSeason:    1,
			wantEpisode:   13,
			wantEpisodes:  []int{13},
			wantAmbiguous: false,
		},
		{
			name:          "bare resolution 1080 before hyphen is ignored",
			fileName:      "Show 1080-13集.mkv",
			wantSeason:    1,
			wantEpisode:   13,
			wantEpisodes:  []int{13},
			wantAmbiguous: false,
		},
		{
			name:          "title trailing number before spaced hyphen is not joined",
			fileName:      "KonoSuba 2 - 03集.mkv",
			wantSeason:    1,
			wantEpisode:   3,
			wantEpisodes:  []int{3},
			wantAmbiguous: false,
		},
		{
			name:          "season prefix S02 before spaced hyphen is not joined",
			fileName:      "Show S02 - 13集.mkv",
			wantSeason:    2,
			wantExplicit:  true,
			wantEpisode:   13,
			wantEpisodes:  []int{13},
			wantAmbiguous: false,
		},
		{
			name:          "collapsed comma-separated pair without counter is marked ambiguous",
			fileName:      "Show - 01, 02.mkv",
			wantSeason:    1,
			wantEpisode:   1,
			wantEpisodes:  []int{1},
			wantAmbiguous: true,
		},
		{
			name:          "collapsed chained plus without counter is marked ambiguous",
			fileName:      "Show - 01+02+03.mkv",
			wantSeason:    1,
			wantEpisode:   1,
			wantEpisodes:  []int{1, 2},
			wantAmbiguous: true,
		},
		{
			name:          "date tag with hyphens does not cause false ambiguity",
			fileName:      "Show - 01 [2024-01-02].mkv",
			wantSeason:    1,
			wantEpisode:   1,
			wantEpisodes:  []int{1},
			wantAmbiguous: false,
		},
		{
			name:          "date tag with slashes under PreserveOriginName does not cause false ambiguity",
			fileName:      "Show - 01 [2024/01/02].mkv",
			opts:          []bangumifile.ParserOption{bangumifile.PreserveOriginName()},
			wantSeason:    1,
			wantEpisode:   1,
			wantEpisodes:  []int{1},
			wantAmbiguous: false,
		},
		{
			name:          "dot-prefixed fullwidth tilde range before 集",
			fileName:      "Show.12～13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "CJK range word 至 before 集",
			fileName:      "Show 第12至13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "CJK range word 到 before 集",
			fileName:      "Show 第12到13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "CJK range word 至 without 第 prefix before 集",
			fileName:      "Show 12至13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "English word-bounded to range before 集",
			fileName:      "Show 12 to 13集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "non-consecutive CJK range word 至 before 集 is ambiguous",
			fileName:      "Show 第12至15集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 15},
			wantAmbiguous: true,
		},
		{
			name:          "fractional range end before 集 is ambiguous",
			fileName:      "Show 12～13.5集.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: true,
		},
		{
			name:          "fractional single episode before 集 is ambiguous",
			fileName:      "Show - 01.5集.mkv",
			wantSeason:    1,
			wantEpisode:   1,
			wantEpisodes:  []int{1},
			wantAmbiguous: true,
		},
		{
			name:          "fractional single episode before 话 is ambiguous",
			fileName:      "Show - 01.5话.mkv",
			wantSeason:    1,
			wantEpisode:   1,
			wantEpisodes:  []int{1},
			wantAmbiguous: true,
		},
		{
			name:          "unrecorded English to joiner without counter is ambiguous",
			fileName:      "Show 12 to 13.mkv",
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12},
			wantAmbiguous: true,
		},
		{
			name:          "positive control dot-prefixed episode with audio channel decimals",
			fileName:      "Show.01 [FLAC 2.0][AAC 5.1].mkv",
			wantSeason:    1,
			wantEpisode:   1,
			wantEpisodes:  []int{1},
			wantAmbiguous: false,
		},
		{
			name:          "positive control dot-prefixed single episode before 集",
			fileName:      "Show.13集.mkv",
			wantSeason:    1,
			wantEpisode:   13,
			wantEpisodes:  []int{13},
			wantAmbiguous: false,
		},
		{
			name:          "custom location CJK range word 至",
			fileName:      "Show 第12集至13集.mkv",
			opts:          []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}集")},
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "custom location CJK range word 到",
			fileName:      "Show 第12集到13集.mkv",
			opts:          []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("第{ep}集")},
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "custom location English to range",
			fileName:      "Show - 12 to 13.mkv",
			opts:          []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 13},
			wantAmbiguous: false,
		},
		{
			name:          "custom location non-consecutive English to range is ambiguous",
			fileName:      "Show - 12 to 15.mkv",
			opts:          []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			wantSeason:    1,
			wantEpisode:   12,
			wantEpisodes:  []int{12, 15},
			wantAmbiguous: true,
		},
		{
			name:          "custom location word boundary rejects toe2 after episode",
			fileName:      "Show - 01 toe2.mkv",
			opts:          []bangumifile.ParserOption{bangumifile.WithEpisodeLocation("- {ep}")},
			wantSeason:    1,
			wantEpisode:   1,
			wantEpisodes:  []int{1},
			wantAmbiguous: false,
		},
	}

	parser := NewParser()
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parser.Parse(context.Background(), tc.fileName, tc.opts...)
			assert.NoError(t, err)
			assert.Equal(t, tc.wantSeason, got.Season)
			assert.Equal(t, tc.wantExplicit, got.HasExplicitSeason)
			assert.Equal(t, tc.wantEpisode, got.Episode)
			assert.Equal(t, tc.wantEpisodes, got.Episodes)
			assert.Equal(t, tc.wantAmbiguous, got.AmbiguousEpisodes)
		})
	}
}

func TestParsePreservesOriginalMetadataWithNormalizedCounter(t *testing.T) {
	parser := NewParser()
	for _, tc := range []struct {
		name  string
		title string
		group string
	}{
		{"[Group] My Anime - 05 [1080p].mkv", "My Anime", "Group"},
		{"[字幕组Ａ] My Anime！ - 第05话 [1080p].mkv", "My Anime！", "字幕组Ａ"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parser.Parse(t.Context(), tc.name, bangumifile.WithEpisodeOffset(-2))
			if !assert.NoError(t, err) {
				return
			}
			assert.Equal(t, 3, got.Episode)
			assert.Equal(t, tc.title, got.AnimeTitle)
			assert.Equal(t, tc.group, got.ReleaseGroup)
		})
	}
}

func BenchmarkParseSingleFile(b *testing.B) {
	parser := NewParser()
	b.ReportAllocs()
	for b.Loop() {
		file, err := parser.Parse(b.Context(), "[Group1] Sample - 05 [1080p].mkv")
		if err != nil || file.Episode != 5 {
			b.Fatal(err, file)
		}
	}
}
