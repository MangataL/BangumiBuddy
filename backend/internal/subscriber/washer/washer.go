package washer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/robfig/cron/v3"
	"github.com/samber/lo"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/episode"
	"github.com/MangataL/BangumiBuddy/internal/notice"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/MangataL/BangumiBuddy/pkg/log"
)

var _ Interface = (*Service)(nil)

type torrentDeleter interface {
	DeleteTorrentOrCleanup(ctx context.Context, torrent downloader.Torrent) error
}

type Dependency struct {
	Config            Config
	Subscriber        subscriber.Interface
	Downloader        torrentDeleter
	TorrentOperator   downloader.TorrentOperator
	TransferFiles     transfer.TransferFilesRepo
	BangumiFileParser bangumifile.Parser
	Notifier          notice.Notifier
	FileAccessible    func(path string) bool
}

type Service struct {
	cfgMu           sync.RWMutex
	execMu          sync.Mutex
	config          Config
	subscriber      subscriber.Interface
	downloader      torrentDeleter
	torrentOperator downloader.TorrentOperator
	transferFiles   transfer.TransferFilesRepo
	bfParser        bangumifile.Parser
	notifier        notice.Notifier
	fileAccessible  func(path string) bool

	cron        *cron.Cron
	cronEntryID cron.EntryID
	closeOnce   sync.Once
}

func New(dep Dependency) *Service {
	cfg := dep.Config
	cfg.ScheduledWashCron = NormalizeWashCron(cfg.ScheduledWashCron)
	fileAccessibleFn := dep.FileAccessible
	if fileAccessibleFn == nil {
		fileAccessibleFn = defaultFileAccessible
	}

	s := &Service{
		config:          cfg,
		subscriber:      dep.Subscriber,
		downloader:      dep.Downloader,
		torrentOperator: dep.TorrentOperator,
		transferFiles:   dep.TransferFiles,
		bfParser:        dep.BangumiFileParser,
		notifier:        dep.Notifier,
		fileAccessible:  fileAccessibleFn,
		cron:            cron.New(),
	}

	s.cfgMu.Lock()
	s.rescheduleLocked(cfg)
	s.cfgMu.Unlock()
	s.cron.Start()
	return s
}

func (s *Service) Close() {
	s.closeOnce.Do(func() {
		<-s.cron.Stop().Done()
	})
}

func (s *Service) getConfig() Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.config
}

func (s *Service) Reload(config interface{}) error {
	cfg, ok := config.(*Config)
	if !ok {
		return errors.New("配置类型错误")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	washCfg := *cfg
	washCfg.ScheduledWashCron = NormalizeWashCron(washCfg.ScheduledWashCron)

	s.cfgMu.Lock()
	s.config = washCfg
	s.rescheduleLocked(washCfg)
	s.cfgMu.Unlock()
	return nil
}

func (s *Service) rescheduleLocked(cfg Config) {
	if s.cronEntryID != 0 {
		s.cron.Remove(s.cronEntryID)
		s.cronEntryID = 0
	}
	if !cfg.EnableScheduledGroupWash {
		return
	}
	sched, err := ParseWashCron(cfg.ScheduledWashCron)
	if err != nil {
		log.Errorf(context.Background(), "解析定时洗版 Cron 表达式失败(%s): %v", cfg.ScheduledWashCron, err)
		return
	}
	scheduledCron := NormalizeWashCron(cfg.ScheduledWashCron)
	s.cronEntryID = s.cron.Schedule(sched, cron.FuncJob(func() {
		s.runScheduledCronJob(scheduledCron)
	}))
}

func (s *Service) runScheduledCronJob(scheduledCron string) {
	runCtx := log.NewContext()
	if _, err := s.runScheduledGroup(runCtx, TriggerScheduled, false, nil, scheduledCron); err != nil {
		log.Errorf(runCtx, "定时洗版执行失败: %v", err)
	}
}

func (s *Service) hasAutoWashEnabled() bool {
	cfg := s.getConfig()
	return cfg.EnablePriorityEpisodeWash || cfg.EnableSameGroupVersionWash
}

func (s *Service) loadTransferTrigger(ctx context.Context, torrentHash string) (downloader.Torrent, subscriber.Bangumi, bool) {
	triggerTorrent, err := s.torrentOperator.Get(ctx, torrentHash)
	if err != nil {
		log.Warnf(ctx, "洗版查询触发种子失败(%s): %v", torrentHash, err)
		return downloader.Torrent{}, subscriber.Bangumi{}, false
	}
	if triggerTorrent.SubscriptionID == "" || triggerTorrent.Status != downloader.TorrentStatusTransferred {
		return downloader.Torrent{}, subscriber.Bangumi{}, false
	}
	triggerSub, err := s.subscriber.Get(ctx, triggerTorrent.SubscriptionID)
	if err != nil {
		log.Warnf(ctx, "洗版查询触发订阅失败(%s): %v", triggerTorrent.SubscriptionID, err)
		return downloader.Torrent{}, subscriber.Bangumi{}, false
	}
	return triggerTorrent, triggerSub, true
}

func (s *Service) runAutoVersionWashLocked(
	ctx context.Context,
	triggerTorrent downloader.Torrent,
	triggerSub subscriber.Bangumi,
	auto bool,
) {
	triggerEpSet := extractTorrentEpisodeSet(ctx, s.bfParser, triggerSub, triggerTorrent)
	if len(triggerEpSet) == 0 {
		return
	}
	scope := &versionWashScope{
		subscription:    triggerSub,
		triggerEpisodes: triggerEpSet,
	}
	if !auto {
		scope.excludeHash = triggerTorrent.Hash
	}
	if _, err := s.runVersionWashLocked(ctx, TriggerAutoTransfer, false, nil, scope); err != nil {
		log.Errorf(ctx, "同订阅版本洗版执行失败(%s): %v", triggerTorrent.Hash, err)
	}
}

func (s *Service) AfterTorrentTransfer(ctx context.Context, torrentHash string, auto bool) {
	if !s.hasAutoWashEnabled() {
		return
	}

	s.execMu.Lock()
	defer s.execMu.Unlock()

	if !s.hasAutoWashEnabled() {
		return
	}
	triggerTorrent, triggerSub, ok := s.loadTransferTrigger(ctx, torrentHash)
	if !ok {
		return
	}

	if s.getConfig().EnablePriorityEpisodeWash {
		if _, err := s.runPriorityEpisodeLocked(ctx, triggerTorrent, triggerSub, auto); err != nil {
			log.Errorf(ctx, "优先级单集洗版执行失败(%s): %v", torrentHash, err)
		}
	}
	if s.getConfig().EnableSameGroupVersionWash {
		s.runAutoVersionWashLocked(ctx, triggerTorrent, triggerSub, auto)
	}
}

func (s *Service) RunManual(ctx context.Context, req RunReq) (RunResp, error) {
	switch req.Mode {
	case ModeScheduledGroup:
		return s.runScheduledGroup(ctx, TriggerManual, req.DryRun, req.TargetSubscriptionIDs, "")
	case ModeSameGroupVersion:
		s.execMu.Lock()
		defer s.execMu.Unlock()
		return s.runVersionWashLocked(ctx, TriggerManual, req.DryRun, req.TargetHashes, nil)
	default:
		return RunResp{}, errs.NewBadRequest("不支持的洗版模式")
	}
}

func (s *Service) runPriorityEpisodeLocked(
	ctx context.Context,
	triggerTorrent downloader.Torrent,
	triggerSub subscriber.Bangumi,
	auto bool,
) (RunResp, error) {
	resp := newRunResp(ModePriorityEpisode, false)

	subs, torrents, files, err := s.loadSeasonSnapshot(ctx, triggerSub.Name, triggerSub.Season)
	if err != nil {
		return resp, err
	}
	targets := planPriorityEpisodeWash(ctx, s.bfParser, subs, torrents, files, triggerTorrent, triggerSub, auto, s.fileAccessible)
	resp.TorrentTargets = targets
	if len(targets) == 0 {
		return resp, nil
	}

	deletedItems := s.executeTorrentTargets(ctx, targets, true, &resp)
	s.notifyResult(ctx, ModePriorityEpisode, TriggerAutoTransfer, false, deletedItems, resp)
	return resp, nil
}

func selectLockedTargets[T any](planned []T, lockedIDs []string, keyFn func(T) string) ([]T, int) {
	plannedByID := make(map[string]T, len(planned))
	for _, target := range planned {
		plannedByID[keyFn(target)] = target
	}
	seen := make(map[string]struct{}, len(lockedIDs))
	selected := make([]T, 0, len(lockedIDs))
	skipped := 0
	for _, id := range lockedIDs {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if target, ok := plannedByID[id]; ok {
			selected = append(selected, target)
		} else {
			skipped++
		}
	}
	return selected, skipped
}

func (s *Service) shouldRunScheduledGroup(
	trigger Trigger,
	dryRun bool,
	lockedSubIDs []string,
	expectedScheduleCron string,
) bool {
	if trigger == TriggerScheduled {
		cfg := s.getConfig()
		return cfg.EnableScheduledGroupWash && cfg.ScheduledWashCron == expectedScheduleCron
	}
	return trigger != TriggerManual || dryRun || len(lockedSubIDs) > 0
}

func (s *Service) executeSubscriptionTargets(
	ctx context.Context,
	selected []WashSubscriptionTarget,
	resp *RunResp,
) []notice.WashDeletedItem {
	deletedItems := make([]notice.WashDeletedItem, 0, len(selected))
	for _, target := range selected {
		deleted, skipped, partialDeleted, failErr := s.deleteSubscriptionTarget(ctx, target, resp)
		deletedItems = append(deletedItems, partialDeleted...)
		if skipped {
			resp.SkippedCount++
			continue
		}
		if failErr != nil {
			resp.Failures = append(resp.Failures, WashFailure{
				TargetID: target.SubscriptionID,
				Name:     subscriptionTargetDisplayName(target),
				Error:    failErr.Error(),
			})
			continue
		}
		if deleted {
			resp.DeletedSubscriptions++
			deletedItems = append(deletedItems, notice.WashDeletedItem{
				BangumiName:  target.BangumiName,
				Season:       target.Season,
				ReleaseGroup: target.ReleaseGroup,
				TargetName:   subscriptionTargetDisplayName(target),
				TargetType:   "subscription",
				Reason:       target.Reason,
			})
		}
	}
	return deletedItems
}

func (s *Service) runScheduledGroup(
	ctx context.Context,
	trigger Trigger,
	dryRun bool,
	lockedSubIDs []string,
	expectedScheduleTime string,
) (RunResp, error) {
	s.execMu.Lock()
	defer s.execMu.Unlock()

	resp := newRunResp(ModeScheduledGroup, dryRun)
	if !s.shouldRunScheduledGroup(trigger, dryRun, lockedSubIDs, expectedScheduleTime) {
		return resp, nil
	}

	if trigger != TriggerManual || dryRun {
		lockedSubIDs = nil
	}
	selected, skipped, err := s.planScheduledGroup(ctx, lockedSubIDs, dryRun)
	if err != nil {
		return resp, err
	}
	resp.SubscriptionTargets = selected
	resp.SkippedCount = skipped
	if dryRun || len(selected) == 0 {
		return resp, nil
	}

	deletedItems := s.executeSubscriptionTargets(ctx, selected, &resp)
	s.notifyResult(ctx, ModeScheduledGroup, trigger, dryRun, deletedItems, resp)
	return resp, nil
}

func (s *Service) listGroupWashSeasons(
	ctx context.Context, confirmedIDs []string,
) (map[episode.SeasonKey][]subscriber.Bangumi, error) {
	req := subscriber.ListBangumiReq{SummaryOnly: true}
	if confirmedIDs == nil {
		subs, err := s.subscriber.List(ctx, req)
		return groupSubsBySeason(subs), err
	}

	seasons := make(map[episode.SeasonKey][]subscriber.Bangumi)
	for ids := range slices.Chunk(lo.Uniq(lo.Compact(confirmedIDs)), 500) {
		req.SubscriptionIDs = ids
		subs, err := s.subscriber.List(ctx, req)
		if err != nil {
			return nil, err
		}
		for _, sub := range subs {
			seasons[episode.SeasonKey{Name: sub.Name, Season: sub.Season}] = nil
		}
	}

	for key := range seasons {
		subs, err := s.subscriber.List(ctx, subscriber.ListBangumiReq{
			Name: key.Name, Season: key.Season, SummaryOnly: true,
		})
		if err != nil {
			return nil, err
		}
		seasons[key] = slices.DeleteFunc(subs, func(sub subscriber.Bangumi) bool {
			return sub.Name != key.Name || sub.Season != key.Season
		})
	}
	return seasons, nil
}

func (s *Service) planScheduledGroup(ctx context.Context, confirmedIDs []string, dryRun bool) ([]WashSubscriptionTarget, int, error) {
	seasons, err := s.listGroupWashSeasons(ctx, confirmedIDs)
	if err != nil {
		return nil, 0, err
	}
	targets := make([]WashSubscriptionTarget, 0)
	for key, subs := range seasons {
		if len(subs) < 2 || !allSubsStopped(subs) {
			continue
		}
		files, err := s.transferFiles.List(ctx, transfer.ListFileTransferredReq{
			BangumiName: key.Name,
			Season:      key.Season,
		})
		if err != nil {
			return nil, 0, err
		}
		accessibleBySub := seasonFileAccessibility(key, files, s.fileAccessible)
		targets = append(targets, planSeasonGroupWashTargets(subs, accessibleBySub)...)
	}
	slices.SortStableFunc(targets, func(a, b WashSubscriptionTarget) int {
		return cmp.Or(
			cmp.Compare(a.BangumiName, b.BangumiName),
			cmp.Compare(a.Season, b.Season),
			cmp.Compare(a.Priority, b.Priority),
			cmp.Compare(a.ReleaseGroup, b.ReleaseGroup),
			cmp.Compare(a.SubscriptionID, b.SubscriptionID),
		)
	})

	skipped := 0
	if confirmedIDs != nil {
		targets, skipped = selectLockedTargets(targets, confirmedIDs, func(target WashSubscriptionTarget) string {
			return target.SubscriptionID
		})
	}
	if dryRun {
		if err := s.fillGroupWashPreviewTorrents(ctx, targets); err != nil {
			return nil, 0, err
		}
		return targets, skipped, nil
	}
	ids := lo.Map(targets, func(target WashSubscriptionTarget, _ int) string { return target.SubscriptionID })
	counts, err := s.torrentOperator.CountSubscriptionTorrents(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range targets {
		targets[i].TorrentCount = counts[targets[i].SubscriptionID]
	}
	return targets, skipped, nil
}

func (s *Service) fillGroupWashPreviewTorrents(ctx context.Context, targets []WashSubscriptionTarget) error {
	magnetTask := false
	for batch := range slices.Chunk(targets, 500) {
		ids := lo.Map(batch, func(target WashSubscriptionTarget, _ int) string { return target.SubscriptionID })
		torrents, _, err := s.torrentOperator.List(ctx, downloader.TorrentFilter{
			SubscriptionIDs: ids,
			MagnetTask:      &magnetTask,
		})
		if err != nil {
			return fmt.Errorf("查询洗版预览种子失败: %w", err)
		}
		namesByID := make(map[string][]string, len(batch))
		for _, torrent := range torrents {
			name := torrent.Name
			if name == "" {
				name = torrent.Hash
			}
			namesByID[torrent.SubscriptionID] = append(namesByID[torrent.SubscriptionID], name)
		}
		for i := range batch {
			names := namesByID[batch[i].SubscriptionID]
			slices.Sort(names)
			batch[i].TorrentNames = names
			batch[i].TorrentCount = len(names)
		}
	}
	return nil
}

func hasStoppedTargetSub(freshSubs []subscriber.Bangumi, targetSubID string) bool {
	if len(freshSubs) < 2 {
		return false
	}
	foundTarget := false
	for _, sub := range freshSubs {
		if sub.Active {
			return false
		}
		if sub.SubscriptionID == targetSubID {
			foundTarget = true
		}
	}
	return foundTarget
}

func (s *Service) hasOtherAccessibleSub(
	freshSubs []subscriber.Bangumi,
	freshFiles []transfer.FileTransferred,
	targetSubID string,
) bool {
	rowBySub := make(map[string]int)
	accessibleBySub := make(map[string]int)
	for _, tf := range freshFiles {
		if tf.SubscriptionID == "" {
			continue
		}
		rowBySub[tf.SubscriptionID]++
		if tf.NewFile != "" && s.fileAccessible(tf.NewFile) {
			accessibleBySub[tf.SubscriptionID]++
		}
	}
	if rowBySub[targetSubID] > 0 {
		return false
	}
	for _, sub := range freshSubs {
		if sub.SubscriptionID != targetSubID && accessibleBySub[sub.SubscriptionID] > 0 {
			return true
		}
	}
	return false
}

func (s *Service) verifySubscriptionWashable(ctx context.Context, target WashSubscriptionTarget) (bool, error) {
	freshSubs, err := s.subscriber.List(ctx, subscriber.ListBangumiReq{
		Name:   target.BangumiName,
		Season: target.Season,
	})
	if err != nil {
		return false, fmt.Errorf("重新校验订阅列表失败: %w", err)
	}
	if !hasStoppedTargetSub(freshSubs, target.SubscriptionID) {
		return false, nil
	}
	freshFiles, err := s.transferFiles.List(ctx, transfer.ListFileTransferredReq{
		BangumiName: target.BangumiName,
		Season:      target.Season,
	})
	if err != nil {
		return false, fmt.Errorf("重新校验转移记录失败: %w", err)
	}
	return s.hasOtherAccessibleSub(freshSubs, freshFiles, target.SubscriptionID), nil
}

func (s *Service) deleteSubTorrents(
	ctx context.Context,
	target WashSubscriptionTarget,
	subTorrents []downloader.Torrent,
	resp *RunResp,
) ([]notice.WashDeletedItem, error) {
	deletedTorrents := make([]notice.WashDeletedItem, 0, len(subTorrents))
	for _, t := range subTorrents {
		outcome, delErr := s.deleteTorrentSafely(ctx, t.Hash, target.SubscriptionID, false)
		switch outcome {
		case deleteOutcomeFailed:
			return deletedTorrents, fmt.Errorf("删除种子(%s)失败: %w", t.Name, delErr)
		case deleteOutcomeDeleted:
			resp.DeletedTorrents++
			targetName := t.Name
			if targetName == "" {
				targetName = t.Hash
			}
			deletedTorrents = append(deletedTorrents, notice.WashDeletedItem{
				BangumiName:  target.BangumiName,
				Season:       target.Season,
				ReleaseGroup: target.ReleaseGroup,
				TargetName:   targetName,
				TargetType:   "torrent",
				Reason:       target.Reason,
			})
		}
	}
	return deletedTorrents, nil
}

func (s *Service) finalizeSubscriptionDeletion(ctx context.Context, target WashSubscriptionTarget) (bool, error) {
	washable, err := s.verifySubscriptionWashable(ctx, target)
	if err != nil || !washable {
		return false, err
	}
	if err := s.transferFiles.Del(ctx, transfer.DeleteFileTransferredReq{
		SubscriptionID: target.SubscriptionID,
	}); err != nil {
		return false, fmt.Errorf("清理转移缓存失败: %w", err)
	}
	if err := s.subscriber.DeleteSubscription(ctx, target.SubscriptionID); err != nil {
		return false, fmt.Errorf("删除订阅失败: %w", err)
	}
	return true, nil
}

func (s *Service) deleteSubscriptionTarget(
	ctx context.Context,
	target WashSubscriptionTarget,
	resp *RunResp,
) (deleted bool, skipped bool, partialDeleted []notice.WashDeletedItem, err error) {
	washable, err := s.verifySubscriptionWashable(ctx, target)
	if err != nil || !washable {
		return false, err == nil, nil, err
	}

	subTorrents, _, err := s.torrentOperator.List(ctx, downloader.TorrentFilter{
		SubscriptionID: target.SubscriptionID,
	})
	if err != nil {
		return false, false, nil, fmt.Errorf("查询订阅种子失败: %w", err)
	}

	deletedTorrents, err := s.deleteSubTorrents(ctx, target, subTorrents, resp)
	if err != nil {
		return false, false, deletedTorrents, err
	}

	deleted, err = s.finalizeSubscriptionDeletion(ctx, target)
	if err != nil || !deleted {
		return false, err == nil, deletedTorrents, err
	}
	return true, false, nil, nil
}

func (s *Service) loadVersionWashSnapshot(
	ctx context.Context,
	scope *versionWashScope,
) ([]subscriber.Bangumi, []downloader.Torrent, []transfer.FileTransferred, error) {
	if scope == nil {
		return s.loadGlobalSnapshot(ctx)
	}
	id := scope.subscription.SubscriptionID
	torrents, _, err := s.torrentOperator.List(ctx, downloader.TorrentFilter{SubscriptionID: id})
	if err != nil {
		return nil, nil, nil, err
	}
	files, err := s.transferFiles.List(ctx, transfer.ListFileTransferredReq{SubscriptionID: id})
	if err != nil {
		return nil, nil, nil, err
	}
	return []subscriber.Bangumi{scope.subscription}, torrents, files, nil
}

func (s *Service) runVersionWashLocked(
	ctx context.Context,
	trigger Trigger,
	dryRun bool,
	lockedHashes []string,
	scope *versionWashScope,
) (RunResp, error) {
	resp := newRunResp(ModeSameGroupVersion, dryRun)
	if trigger == TriggerManual && !dryRun && len(lockedHashes) == 0 {
		return resp, nil
	}

	subs, torrents, files, err := s.loadVersionWashSnapshot(ctx, scope)
	if err != nil {
		return resp, err
	}

	planned := planVersionWash(ctx, s.bfParser, subs, torrents, files, scope, s.fileAccessible)
	if dryRun {
		resp.TorrentTargets = planned
		return resp, nil
	}

	selected := planned
	if trigger == TriggerManual {
		var skipped int
		selected, skipped = selectLockedTargets(planned, lockedHashes, func(t WashTorrentTarget) string {
			return t.Hash
		})
		resp.SkippedCount += skipped
	}
	resp.TorrentTargets = selected
	if len(selected) == 0 {
		return resp, nil
	}

	deletedItems := s.executeTorrentTargets(ctx, selected, true, &resp)
	s.notifyResult(ctx, ModeSameGroupVersion, trigger, dryRun, deletedItems, resp)
	return resp, nil
}

func (s *Service) executeTorrentTargets(
	ctx context.Context,
	targets []WashTorrentTarget,
	requireTransferred bool,
	resp *RunResp,
) []notice.WashDeletedItem {
	deletedItems := make([]notice.WashDeletedItem, 0, len(targets))
	for _, target := range targets {
		outcome, err := s.deleteTorrentSafely(ctx, target.Hash, target.SubscriptionID, requireTransferred)
		switch outcome {
		case deleteOutcomeDeleted:
			resp.DeletedTorrents++
			deletedItems = append(deletedItems, notice.WashDeletedItem{
				BangumiName:  target.BangumiName,
				Season:       target.Season,
				ReleaseGroup: target.ReleaseGroup,
				TargetName:   target.TorrentName,
				TargetType:   "torrent",
				Reason:       target.Reason,
			})
		case deleteOutcomeSkipped:
			resp.SkippedCount++
		case deleteOutcomeFailed:
			resp.Failures = append(resp.Failures, WashFailure{
				TargetID: target.Hash,
				Name:     target.TorrentName,
				Error:    err.Error(),
			})
		}
	}
	return deletedItems
}

type deleteOutcome int

const (
	deleteOutcomeDeleted deleteOutcome = iota
	deleteOutcomeSkipped
	deleteOutcomeFailed
)

func matchesDeletableTorrent(
	torrent downloader.Torrent,
	expectedSubscriptionID string,
	requireTransferred bool,
) bool {
	if torrent.SubscriptionID == "" {
		return false
	}
	if expectedSubscriptionID != "" && torrent.SubscriptionID != expectedSubscriptionID {
		return false
	}
	return !requireTransferred || torrent.Status == downloader.TorrentStatusTransferred
}

func (s *Service) loadDeletableTorrent(
	ctx context.Context,
	hash, expectedSubscriptionID string,
	requireTransferred bool,
) (downloader.Torrent, deleteOutcome, error) {
	torrent, err := s.torrentOperator.Get(ctx, hash)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return downloader.Torrent{}, deleteOutcomeSkipped, nil
		}
		return downloader.Torrent{}, deleteOutcomeFailed, fmt.Errorf("查询种子失败: %w", err)
	}
	if !matchesDeletableTorrent(torrent, expectedSubscriptionID, requireTransferred) {
		return downloader.Torrent{}, deleteOutcomeSkipped, nil
	}
	return torrent, deleteOutcomeDeleted, nil
}

func (s *Service) deleteTorrentSafely(ctx context.Context, hash, expectedSubscriptionID string, requireTransferred bool) (deleteOutcome, error) {
	torrent, loadOutcome, err := s.loadDeletableTorrent(ctx, hash, expectedSubscriptionID, requireTransferred)
	if loadOutcome != deleteOutcomeDeleted {
		return loadOutcome, err
	}

	if s.downloader == nil {
		return deleteOutcomeFailed, errors.New("下载器未初始化")
	}

	if err := s.downloader.DeleteTorrentOrCleanup(ctx, torrent); err != nil {
		return deleteOutcomeFailed, err
	}
	return deleteOutcomeDeleted, nil
}

func (s *Service) loadSeasonSnapshot(ctx context.Context, bangumiName string, season int) ([]subscriber.Bangumi, []downloader.Torrent, []transfer.FileTransferred, error) {
	subs, err := s.subscriber.List(ctx, subscriber.ListBangumiReq{
		Name:   bangumiName,
		Season: season,
	})
	if err != nil {
		return nil, nil, nil, err
	}
	if len(subs) == 0 {
		return nil, nil, nil, nil
	}
	subIDs := make([]string, 0, len(subs))
	for _, sub := range subs {
		subIDs = append(subIDs, sub.SubscriptionID)
	}
	torrents, _, err := s.torrentOperator.List(ctx, downloader.TorrentFilter{
		SubscriptionIDs: subIDs,
	})
	if err != nil {
		return nil, nil, nil, err
	}
	files, err := s.transferFiles.List(ctx, transfer.ListFileTransferredReq{
		BangumiName: bangumiName,
		Season:      season,
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return subs, torrents, files, nil
}

func (s *Service) loadGlobalSnapshot(ctx context.Context) ([]subscriber.Bangumi, []downloader.Torrent, []transfer.FileTransferred, error) {
	subs, err := s.subscriber.List(ctx, subscriber.ListBangumiReq{})
	if err != nil {
		return nil, nil, nil, err
	}
	if len(subs) == 0 {
		return nil, nil, nil, nil
	}
	torrents, _, err := s.torrentOperator.List(ctx, downloader.TorrentFilter{
		MagnetTask: lo.ToPtr(false),
	})
	if err != nil {
		return nil, nil, nil, err
	}
	files, err := s.transferFiles.List(ctx, transfer.ListFileTransferredReq{})
	if err != nil {
		return nil, nil, nil, err
	}
	return subs, torrents, files, nil
}

func (s *Service) notifyResult(
	ctx context.Context,
	mode Mode,
	trigger Trigger,
	dryRun bool,
	deletedItems []notice.WashDeletedItem,
	resp RunResp,
) {
	if dryRun || s.notifier == nil {
		return
	}
	deletedTotal := resp.DeletedSubscriptions + resp.DeletedTorrents
	if deletedTotal == 0 && len(resp.Failures) == 0 {
		return
	}
	var washErr error
	if len(resp.Failures) > 0 {
		lines := make([]string, 0, len(resp.Failures))
		for _, f := range resp.Failures {
			lines = append(lines, fmt.Sprintf("%s: %s", f.Name, f.Error))
		}
		washErr = errors.New(strings.Join(lines, "\n"))
	}
	if err := s.notifier.NoticeWashed(ctx, notice.NoticeWashedReq{
		Mode:    string(mode),
		Trigger: string(trigger),
		Deleted: deletedItems,
		Error:   washErr,
	}); err != nil {
		log.Warnf(ctx, "发送洗版通知失败: %v", err)
	}
}

func subscriptionTargetDisplayName(target WashSubscriptionTarget) string {
	if target.ReleaseGroup != "" {
		return target.ReleaseGroup
	}
	return target.SubscriptionID
}
