package anito

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
)

func TestNameCacheKeysAndLimits(t *testing.T) {
	p := NewParser().(*parser)
	const name = "[字幕组Ａ] My Anime！ - 第05话 [1080p].mkv"
	for _, dir := range []string{"Season 1/", "Season 2/"} {
		got, err := p.Parse(t.Context(), dir+name)
		require.NoError(t, err)
		assert.Equal(t, "My Anime！", got.AnimeTitle)
		assert.Equal(t, "字幕组Ａ", got.ReleaseGroup)
	}
	require.Equal(t, 1, p.names.Len())
	assert.True(t, p.names.Contains(name))

	ascii, err := p.Parse(t.Context(), "[字幕组A] My Anime! - 第05话 [1080p].mkv")
	require.NoError(t, err)
	assert.Equal(t, "My Anime!", ascii.AnimeTitle)
	assert.Equal(t, "字幕组A", ascii.ReleaseGroup)
	const original = "Season 1/" + name
	_, err = p.Parse(t.Context(), original, bangumifile.PreserveOriginName())
	require.NoError(t, err)
	assert.True(t, p.names.Contains(original))
	assert.Equal(t, 3, p.names.Len())
}

func TestNameCacheSkipsInvalidAndLongInputs(t *testing.T) {
	p := NewParser().(*parser)
	const name = "Sample - 03.mkv"
	missing := bangumifile.WithEpisodeLocation("第{ep}话")
	_, err := p.Parse(t.Context(), name, missing)
	require.Error(t, err)
	_, err = p.Parse(t.Context(), name, missing, bangumifile.IgnoreValidateEpisode())
	require.NoError(t, err)
	_, err = p.Parse(t.Context(), "Unknown.mkv", bangumifile.IgnoreValidateEpisode())
	require.NoError(t, err)
	assert.Zero(t, p.names.Len())

	for _, long := range []string{strings.Repeat("字", 350) + name, strings.Repeat("dir/", 300) + name} {
		got, err := p.Parse(t.Context(), long)
		require.NoError(t, err)
		assert.Equal(t, 3, got.Episode)
	}
	assert.Zero(t, p.names.Len())
	_, err = p.Parse(t.Context(), name)
	require.NoError(t, err)
	assert.True(t, p.names.Contains(name))
}

func TestNameCacheEvictsLeastRecentlyUsed(t *testing.T) {
	p := NewParser().(*parser)
	name := func(i int) string { return fmt.Sprintf("[Group%d] Sample - 05.mkv", i) }
	read := func(i int) {
		t.Helper()
		_, err := p.Parse(t.Context(), name(i))
		require.NoError(t, err)
	}
	for i := range 512 {
		read(i)
	}
	read(0)
	read(512)
	require.Equal(t, 512, p.names.Len())
	assert.True(t, p.names.Contains(name(0)))
	assert.False(t, p.names.Contains(name(1)))
	assert.True(t, p.names.Contains(name(512)))
}

func TestParseReappliesOptions(t *testing.T) {
	p := NewParser()
	const name = "Show 第12话+第13话.mkv"
	first, err := p.Parse(t.Context(), name, bangumifile.WithEpisodeOffset(1))
	require.NoError(t, err)
	require.Equal(t, []int{13, 14}, first.Episodes)
	first.Episodes[0] = 999

	_, err = p.Parse(t.Context(), name, bangumifile.WithEpisodeLocation("- {ep}"))
	require.Error(t, err)
	ignored, err := p.Parse(t.Context(), name, bangumifile.WithEpisodeLocation("- {ep}"),
		bangumifile.IgnoreValidateEpisode(), bangumifile.WithEpisodeOffset(4))
	require.NoError(t, err)
	assert.Equal(t, 4, ignored.Episode)
	assert.Empty(t, ignored.Episodes)

	shifted, err := p.Parse(t.Context(), name, bangumifile.WithEpisodeLocation("第{ep}话"),
		bangumifile.WithEpisodeOffset(-12))
	require.NoError(t, err)
	assert.Equal(t, []int{0, 1}, shifted.Episodes)
	assert.True(t, shifted.AmbiguousEpisodes)
	again, err := p.Parse(t.Context(), name)
	require.NoError(t, err)
	assert.Equal(t, []int{12, 13}, again.Episodes)
	assert.False(t, again.AmbiguousEpisodes)
}

func TestParseConcurrentOptions(t *testing.T) {
	p := NewParser()
	var wg sync.WaitGroup
	for offset := range 16 {
		wg.Go(func() {
			for range 20 {
				got, err := p.Parse(t.Context(), "Show 第12话+第13话.mkv", bangumifile.WithEpisodeOffset(offset))
				if !assert.NoError(t, err) || !assert.Equal(t, []int{12 + offset, 13 + offset}, got.Episodes) {
					return
				}
				got.Episodes[0] = -1
			}
		})
	}
	wg.Wait()
}

func BenchmarkParseRotatingNames(b *testing.B) {
	p := NewParser()
	names := make([]string, 1024)
	for i := range names {
		names[i] = fmt.Sprintf("[Group%d] Sample - 05 [1080p].mkv", i)
	}
	i := 0
	b.ReportAllocs()
	for b.Loop() {
		got, err := p.Parse(b.Context(), names[i%len(names)])
		if err != nil || got.Episode != 5 {
			b.Fatal(err, got)
		}
		i++
	}
}
