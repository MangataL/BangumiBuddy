package scrape

import (
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/beevik/etree"
	"github.com/pkg/errors"
	"github.com/robfig/cron/v3"

	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/network"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

var _ Interface = (*Scraper)(nil)

type Dependency struct {
	Config
	Repository Repository
	MetaParser meta.Parser
	Network    network.HTTPClientProvider
}

type Repository interface {
	Add(ctx context.Context, task MetadataCheckTask) error
	Get(ctx context.Context, id uint) (MetadataCheckTask, error)
	List(ctx context.Context) ([]MetadataCheckTask, error)
	Delete(ctx context.Context, filePath string) error
	UpdateStatuses(ctx context.Context, filePath string, statuses []ScrapeStatus) error
	Clean(ctx context.Context) error
}

type Scraper struct {
	mu          sync.Mutex
	config      Config
	repo        Repository
	metaParser  meta.Parser
	network     network.HTTPClientProvider
	cron        *cron.Cron
	cronEntryID cron.EntryID
}

func NewScraper(dep Dependency) *Scraper {
	scraper := &Scraper{
		config:     dep.Config,
		repo:       dep.Repository,
		metaParser: dep.MetaParser,
		network:    dep.Network,
		cron:       cron.New(),
	}

	if sched, err := dep.Config.schedule(); err != nil {
		log.Errorf(context.Background(), "解析元数据补全 Cron 表达式失败(%s): %v", dep.Config.CheckCron, err)
	} else {
		scraper.cronEntryID = scraper.cron.Schedule(sched, cron.FuncJob(scraper.runScheduledCheck))
	}
	scraper.cron.Start()
	return scraper
}

func (s *Scraper) runScheduledCheck() {
	s.checkMetadata(log.NewContext())
}

func (s *Scraper) OnSubscriptionFileProcessed(ctx context.Context, file events.SubscriptionFileProcessed) error {
	if file.Outcome != events.FileTransferred {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.config.Enable {
		return nil
	}

	task := MetadataCheckTask{
		TMDBID:      file.Media.TMDBID,
		FilePath:    file.LibraryPath,
		BangumiName: file.Media.Name,
		PosterURL:   file.Media.PosterURL,
		Season:      file.Media.Season,
		Episode:     file.Episode,
		Statuses:    []ScrapeStatus{ScrapeStatusPending},
	}

	if err := s.repo.Add(ctx, task); err != nil {
		return errors.WithMessage(err, "添加元数据填充任务失败")
	}

	return nil
}

func (s *Scraper) ListTasks(ctx context.Context) ([]MetadataCheckTask, error) {
	return s.repo.List(ctx)
}

func (s *Scraper) TriggerScrape(ctx context.Context, id uint) error {
	task, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	return s.processTask(ctx, task)
}

func (s *Scraper) TriggerScrapeAll(ctx context.Context) error {
	tasks, err := s.repo.List(ctx)
	if err != nil {
		return errors.WithMessage(err, "获取任务列表失败")
	}

	for _, task := range tasks {
		if err := s.processTask(ctx, task); err != nil {
			log.Errorf(ctx, "处理元数据填充任务失败(FilePath=%s): %v", task.FilePath, err)
		}
	}
	return nil
}

func (s *Scraper) checkMetadata(ctx context.Context) {
	if !s.Enable() {
		return
	}

	tasks, err := s.repo.List(ctx)
	if err != nil {
		log.Errorf(ctx, "获取元数据填充任务列表失败: %v", err)
		return
	}

	if len(tasks) == 0 {
		return
	}

	log.Infof(ctx, "开始巡检元数据，共 %d 个任务", len(tasks))

	for _, task := range tasks {
		if err := s.processTask(ctx, task); err != nil {
			log.Errorf(ctx, "处理元数据填充任务失败(FilePath=%s): %v", task.FilePath, err)
		}
	}
}

func (s *Scraper) processTask(ctx context.Context, task MetadataCheckTask) error {
	if !fileExists(task.FilePath) {
		log.Infof(ctx, "文件 %s 已不存在，不再处理元数据", task.FilePath)
		_ = s.repo.Delete(ctx, task.FilePath)
		return nil
	}
	// 1. 推导 NFO 文件路径
	nfoPath := strings.TrimSuffix(task.FilePath, filepath.Ext(task.FilePath)) + ".nfo"

	// 2. 检查 NFO 文件是否存在
	if !fileExists(nfoPath) {
		log.Debugf(ctx, "NFO 文件不存在，等待下次轮询: %s", nfoPath)
		return nil // 等待下次轮询
	}

	// 3. 解析 NFO 文件
	nfoData, err := s.parseNFO(nfoPath)
	if err != nil {
		return errors.WithMessage(err, "解析 NFO 文件失败")
	}

	if nfoData.season == 0 || nfoData.episode == 0 {
		log.Debugf(ctx, "NFO 文件中没有季数或集数，等待下次轮询: %s", nfoPath)
		return nil // 等待下次轮询
	}

	// 4. 从 TMDB 获取正确的元数据
	episodeDetails, err := s.metaParser.GetEpisodeDetails(ctx, task.TMDBID, nfoData.season, nfoData.episode)
	if err != nil {
		return errors.WithMessage(err, "获取 TMDB 单集元数据失败")
	}
	imageAlreadyChecked := !slices.Contains(task.Statuses, ScrapeStatusMissingImage) && !slices.Contains(task.Statuses, ScrapeStatusPending)
	// 5. 如果需要更新，则更新 NFO
	if s.nfoNeedUpdate(nfoData, episodeDetails, imageAlreadyChecked) {
		allUpdated, err := s.updateNFO(ctx, nfoPath, nfoData, episodeDetails, imageAlreadyChecked)
		if err != nil {
			return errors.WithMessage(err, "更新 NFO 文件失败")
		}
		if !allUpdated {
			if err := s.repo.UpdateStatuses(ctx, task.FilePath, s.nfoStatus(nfoData, episodeDetails)); err != nil {
				return errors.WithMessage(err, "更新任务状态失败")
			}
			return nil
		}
	}

	// 所有元数据都正确，立即删除任务
	if err := s.repo.Delete(ctx, task.FilePath); err != nil {
		log.Warnf(ctx, "删除任务失败: %v", err)
	}

	return nil
}

type nfoData struct {
	doc        *etree.Document
	title      string
	plot       string
	posterPath string
	season     int
	episode    int
}

// parseNFO 解析 NFO 文件，提取关键信息
func (s *Scraper) parseNFO(path string) (*nfoData, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.WithMessage(err, "读取 NFO 文件失败")
	}

	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(data); err != nil {
		return nil, errors.WithMessage(err, "解析 XML 失败")
	}

	root := doc.SelectElement("episodedetails")
	if root == nil {
		return nil, errors.New("NFO 文件格式错误：缺少 episodedetails 根节点")
	}

	var title, plot, posterPath string
	var season, episode int

	if el := root.SelectElement("title"); el != nil {
		title = el.Text()
	}
	if el := root.SelectElement("plot"); el != nil {
		plot = el.Text()
	}
	if el := root.SelectElement("season"); el != nil {
		fmt.Sscanf(el.Text(), "%d", &season)
	}
	if el := root.SelectElement("episode"); el != nil {
		fmt.Sscanf(el.Text(), "%d", &episode)
	}
	if el := root.SelectElement("art"); el != nil {
		if posterEl := el.SelectElement("poster"); posterEl != nil {
			posterPath = posterEl.Text()
		}
	}

	return &nfoData{
		doc:        doc,
		title:      title,
		plot:       plot,
		posterPath: posterPath,
		season:     season,
		episode:    episode,
	}, nil
}

// nfoNeedUpdate 检查元数据是否需要更新
func (s *Scraper) nfoNeedUpdate(nfo *nfoData, details meta.EpisodeDetails, imageAlreadyChecked bool) bool {
	if utils.EpisodeNameInvalid(nfo.title) {
		return true
	}
	if s.nfoPlotInvalid(nfo, details) {
		return true
	}
	if details.StillPath != "" && !imageAlreadyChecked {
		return true
	}
	return false
}

func (s *Scraper) nfoPlotInvalid(nfo *nfoData, details meta.EpisodeDetails) bool {
	return nfo.plot == "" || details.Overview == "" || (details.Overview != "" && nfo.plot != details.Overview)
}

func (s *Scraper) nfoStatus(nfo *nfoData, details meta.EpisodeDetails) []ScrapeStatus {
	var statuses []ScrapeStatus
	if utils.EpisodeNameInvalid(details.Name) {
		statuses = append(statuses, ScrapeStatusMissingTitle)
	}
	if details.Overview == "" {
		statuses = append(statuses, ScrapeStatusMissingPlot)
	}
	if details.StillPath == "" || nfo.posterPath == "" {
		statuses = append(statuses, ScrapeStatusMissingImage)
	}
	return statuses
}

func posterExtFromStillPath(stillPath string) string {
	parsedURL, err := url.Parse(stillPath)
	if err == nil && parsedURL.Path != "" {
		if ext := path.Ext(parsedURL.Path); ext != "" {
			return ext
		}
	}
	return filepath.Ext(stillPath)
}

func ensurePosterPath(root *etree.Element, nfoPath string, nfo *nfoData, stillPath string) bool {
	if nfo.posterPath != "" {
		return false
	}

	posterPath := strings.TrimSuffix(nfoPath, filepath.Ext(nfoPath)) + "-thumb" + posterExtFromStillPath(stillPath)
	artEl := root.SelectElement("art")
	if artEl == nil {
		artEl = root.CreateElement("art")
	}

	posterEl := artEl.SelectElement("poster")
	if posterEl == nil {
		posterEl = artEl.CreateElement("poster")
	}
	posterEl.SetText(posterPath)
	nfo.posterPath = posterPath
	return true
}

// updateNFO 更新 NFO 文件
func (s *Scraper) updateNFO(ctx context.Context, path string, nfo *nfoData, details meta.EpisodeDetails, imageAlreadyChecked bool) (allUpdated bool, err error) {
	nfoUpdated := false
	var (
		titleUpdated bool
		plotUpdated  bool
		imageUpdated bool
	)

	root := nfo.doc.SelectElement("episodedetails")
	if root == nil {
		return false, errors.New("NFO 格式错误：缺少 episodedetails")
	}

	// 更新 title
	if !utils.EpisodeNameInvalid(details.Name) {
		if el := root.SelectElement("title"); el != nil {
			el.SetText(details.Name)
			nfoUpdated = true
			titleUpdated = true
		}
	}

	// 更新 plot
	if details.Overview != "" {
		if el := root.SelectElement("plot"); el != nil {
			el.SetText(details.Overview)
			nfoUpdated = true
			plotUpdated = true
		}
	}

	// 更新图片（仅在未检查过时执行）
	if !imageAlreadyChecked && details.StillPath != "" {
		if ensurePosterPath(root, path, nfo, details.StillPath) {
			nfoUpdated = true
		}

		// 下载图片并比对
		if err := s.checkAndReplaceImage(ctx, nfo.posterPath, details.StillPath); err != nil {
			log.Warnf(ctx, "更新图片失败: %v", err)
			return false, errors.WithMessage(err, "更新图片失败")
		}

		imageUpdated = true
	}

	// 写回 NFO 文件
	if nfoUpdated {
		nfo.doc.Indent(2)
		if err := nfo.doc.WriteToFile(path); err != nil {
			return false, errors.WithMessage(err, "写入 NFO 文件失败")
		}
	}
	if titleUpdated && plotUpdated && (imageUpdated || imageAlreadyChecked) {
		return true, nil
	}

	return false, nil
}

// checkAndReplaceImage 下载图片、比对 MD5 并在需要时替换（一次性操作）
func (s *Scraper) checkAndReplaceImage(ctx context.Context, currentPosterPath, posterPath string) error {
	// 下载 TMDB 图片（只下载一次）
	newImageData, err := s.downloadImage(ctx, posterPath)
	if err != nil {
		return errors.WithMessage(err, "下载 TMDB 图片失败")
	}

	// 计算新图片的 MD5
	newMD5 := md5.Sum(newImageData)

	// 读取当前图片并计算 MD5
	var currentMD5 [16]byte
	var currentModTime time.Time
	needReplace := true
	if stat, err := os.Stat(currentPosterPath); err == nil {
		currentModTime = stat.ModTime()
		currentImageData, err := os.ReadFile(currentPosterPath)
		if err == nil {
			currentMD5 = md5.Sum(currentImageData)
			needReplace = (newMD5 != currentMD5)
		}
	}

	// 如果需要替换
	if needReplace {
		minModTime := time.Time{}
		if !currentModTime.IsZero() {
			minModTime = currentModTime.Add(time.Second)
		}
		return replaceFileAtomically(currentPosterPath, newImageData, 0644, minModTime)
	}

	return nil
}

func replaceFileAtomically(path string, data []byte, mode os.FileMode, minModTime time.Time) error {
	dir := filepath.Dir(path)
	tempFile, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}

	tempPath := tempFile.Name()
	removeTempFile := true
	defer func() {
		if removeTempFile {
			_ = os.Remove(tempPath)
		}
	}()

	n, err := tempFile.Write(data)
	if err != nil {
		_ = tempFile.Close()
		return err
	}
	if n != len(data) {
		_ = tempFile.Close()
		return io.ErrShortWrite
	}
	if err := tempFile.Chmod(mode); err != nil {
		_ = tempFile.Close()
		return err
	}
	if err := tempFile.Sync(); err != nil {
		_ = tempFile.Close()
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}

	modTime := time.Now()
	if modTime.Before(minModTime) {
		modTime = minModTime
	}
	if err := os.Chtimes(tempPath, modTime, modTime); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}

	removeTempFile = false
	return nil
}

// downloadImage 下载 TMDB 图片
func (s *Scraper) downloadImage(ctx context.Context, tmdbImagePath string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tmdbImagePath, nil)
	if err != nil {
		return nil, err
	}

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载图片失败，状态码: %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}

var (
	defaultClient = &http.Client{Timeout: 30 * time.Second}
)

func (s *Scraper) httpClient() *http.Client {
	if s.network == nil {
		return defaultClient
	}
	return s.network.HTTPClient(30 * time.Second)
}

// fileExists 检查文件是否存在
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (s *Scraper) Close() {
	<-s.cron.Stop().Done()
}

func (s *Scraper) Enable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.config.Enable
}

func (s *Scraper) Reload(config interface{}) error {
	cfg, ok := config.(*Config)
	if !ok {
		return errors.New("配置类型错误")
	}
	sched, err := cfg.schedule()
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.config = *cfg
	s.cron.Remove(s.cronEntryID)
	s.cronEntryID = s.cron.Schedule(sched, cron.FuncJob(s.runScheduledCheck))
	s.mu.Unlock()

	if !cfg.Enable {
		if err := s.repo.Clean(context.Background()); err != nil {
			log.Warnf(context.Background(), "清空任务失败: %v", err)
		}
	}
	return nil
}
