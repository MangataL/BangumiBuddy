"""在隔离生产构建上验收订阅、磁力任务、RSS 去重和一分钟下载监控。"""

import argparse
import json
import sqlite3
import tempfile
import threading
import time
from contextlib import ExitStack, closing
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import parse_qs, urlencode, urlsplit

import verify
from verify import checked


def torrent_hash(number):
    return f"{number:040x}"


def video(number):
    return f"[Test] Sample - {number:02}.mkv"


class DownloadAPI(verify.Boundaries):
    """故意逆序返回状态，并模拟未加入标签、缺少种子、未选文件。"""

    def do_GET(self):
        url = urlsplit(self.path)
        query = parse_qs(url.query)
        if url.path == "/api/v2/torrents/info":
            monitored = query.get("tag") == ["BangumiBuddy"]
            ids = query["hashes"][0].split("|") if "hashes" in query else self.server.torrents
            self.server.calls.append(("monitor" if monitored else "info", list(ids)))
            self.reply([
                self.server.torrents[h] for h in reversed(ids)
                if h in self.server.torrents and not (monitored and h == torrent_hash(14))
            ])
        elif url.path == "/api/v2/torrents/properties":
            h = query["hash"][0]
            self.server.calls.append(("properties", h))
            self.reply({"comment": f"任务异常 {int(h, 16)}"})
        elif url.path == "/api/v2/torrents/files":
            h = query["hash"][0]
            self.server.calls.append(("files", h))
            self.reply([
                {"index": 0, "name": video(int(h, 16)), "priority": 1, "progress": 1, "size": 100},
                {"index": 1, "name": "skip.txt", "priority": 0, "progress": 0, "size": 40},
            ])
        else:
            super().do_GET()


def seed(db, server):
    db.executemany(
        """INSERT INTO bangumis(subscription_id,name,season,active,release_group,rss_link,
           priority,episode_total_num,include_regs,exclude_regs,created_at,overview)
           VALUES(?,?,1,?,?,?,?,12,'["Verify"]','["Excluded"]',datetime('now'),'简介')""",
        [(sid, name, active, group, f"http://127.0.0.1:{server.server_port}/rss/{n}", n)
         for n, (sid, name, active, group) in enumerate([
             ("live", "下载测试", True, "Test"), ("old", "重复测试", False, "Old"),
             ("current", "重复测试", True, "New")], 1)],
    )
    files = [{"fileName": video(i), "episode": i, "season": 1, "media": True, "download": True}
             for i in range(1, 101)]
    for i in [*range(1, 18), *range(101, 111)]:
        h = torrent_hash(i)
        task = f"task-{i}" if i > 100 else ""
        if task:
            db.execute(
                """INSERT INTO magnet_tasks(task_id,torrent_hash,torrent_name,torrent_files,
                   status,download_type,created_at) VALUES(?,?,?,?,'init success','tv',datetime('now'))""",
                (task, h, f"Sample Pack {i}", json.dumps(files)),
            )
        sub = {15: "old", 16: "current"}.get(i, "live")
        transferred = i in (15, 16)
        name = f"[{sub}] Repeat - 01.mkv" if transferred else video(i)
        db.execute(
            """INSERT INTO torrents(hash,subscription_id,task_id,status,path,name,file_names,
               rss_guid,created_at,updated_at) VALUES(?,?,?,?,'/dl',?,?,?,datetime('now'),datetime('now'))""",
            (h, "" if task else sub, task, "transferred" if transferred else "downloading",
             name, name if transferred else "", f"RSS {i}",),
        )
        if i != 17:
            server.torrents[h] = dict(hash=h, name=name, size=50000 + i, progress=(i % 100) / 20,
                                      dlspeed=i * 1024, state="downloading", amount_left=10)
    db.execute(
        """INSERT INTO file_transferred(origin_file,new_file,new_file_id,subscription_id,bangumi_name,season)
           VALUES('/dl/[current] Repeat - 01.mkv','/library/01.mkv','重复测试/1/1','current','重复测试',1)"""
    )
    db.commit()


def check_lists(session, server):
    def get(route):
        return session.api("GET", route)

    cards = get("/bangumis/base?active=true")
    checked(len(cards) == 2 and all(c["overview"] == "简介" for c in cards), "卡片信息异常")
    compact = get("/bangumis/base?active=true&summary=true")
    expected = [{k: v for k, v in card.items() if k not in ("overview", "backdropURL", "genres")}
                for card in cards]
    checked(sorted(compact, key=lambda c: c["bangumiName"]) == sorted(expected, key=lambda c: c["bangumiName"]),
            "卡片摘要与完整分组不一致")
    one = get("/bangumis/base?" + urlencode({"name": "下载测试", "season": 1, "summary": 1}))
    checked(one == [card for card in compact if card["bangumiName"] == "下载测试"],
            "单季摘要未使用相同的筛选和布尔参数")
    checked(set(get("/bangumis/cleanable")) == {"old", "current"}, "可清理的季度不匹配")
    checked(get("/bangumis/cleanable?active=true") == [], "停用组影响启用筛选")
    overview = get("/bangumis/current/episodes")
    checked(len(overview["releaseGroups"]) == 2 and overview["duplicateEpisodeCount"] == 1,
            "停用字幕组在同季总览中丢失")
    old, = get("/bangumis/old/torrents")
    checked(old["duplicated"] and old["effectiveStatus"] == "superseded", "被替代状态错误")
    checked(not server.calls, "已转移任务不应请求下载器")
    rows = get("/bangumis/live/torrents")
    checked([r["episode"] for r in rows] == list(range(14, 0, -1)), "漏项、排序或下载中预览错误")
    for row in rows:
        i = row["episode"]
        checked(row["hash"] == torrent_hash(i) and row["downloadSpeed"] == i * 1024
                and row["progress"] == i / 20, "下载状态与文件错配")
    tasks = get("/magnets?page=1&page_size=10")
    checked(tasks["total"] == len(tasks["tasks"]) == 10, "磁力任务分页异常")
    for i, task in zip(range(110, 100, -1), tasks["tasks"]):
        checked(task["taskID"] == f"task-{i}" and task["torrent"]["size"] == 50000 + i
                and task["progress"] == (i % 100) / 20 and len(task["torrent"]["files"]) == 100,
                "磁力进度或清单错误")
    compact = get("/magnets?page=1&page_size=10&summary=true")
    for task in tasks["tasks"]:
        del task["torrent"]["files"], task["magnetLink"]
    checked(compact == tasks, "磁力摘要缺少进度字段或携带了文件清单")
    del server.torrents[torrent_hash(101)]
    detail = get("/magnets/task-101")
    checked(detail["downloadStatus"] == "downloading" and len(detail["mediaCandidates"]) == 100,
            "下载器缺失时应保留磁力任务和详情")
    guid = "[Verify] Verify Show - 01"
    session.api("POST", "/bangumis/live/rss_match", {"guids": [guid], "processed": True})
    match, = get("/bangumis/live/rss_match")
    checked(match["guid"] == guid and match["match"] and match["processed"], "已处理 RSS 应匹配")
    session.api("POST", "/bangumis/live/rss_match", {"guids": [guid], "processed": False})
    unmarked, = get("/bangumis/live/rss_match")
    checked(not unmarked["processed"] and unmarked["match"], "撤销标记后仍复用了旧的处理状态")
    session.api("POST", "/bangumis/live/rss_match", {"guids": [guid], "processed": True})
    count = len(server.calls)
    session.api("POST", "/bangumis/live/download")
    checked(len(server.calls) == count and not server.added, "已处理项被重复提交")


def check_repeated_reads(session, server, db):
    """同一进程反复读取相同文件名，后续请求必须使用最新规则和下载状态。"""
    def check_season(episode, duplicate):
        row, = session.api("GET", "/bangumis/old/torrents")
        checked(row.get("episode") == episode, "重复读取文件时未应用最新集数规则")
        overview = session.api("GET", "/bangumis/current/episodes")
        checked(overview["duplicateEpisodeCount"] == int(duplicate), "总览仍在使用旧的重复集数")

    check_season(1, True)
    for offset, location, expected in [(1, "- {ep}", 2), (0, "第{ep}话", None), (0, "", 1)]:
        session.api("PUT", "/bangumis/old", {
            "active": False, "episodeOffset": offset, "episodeLocation": location, "priority": 2,
            "episodeTotalNum": 12, "includeRegs": ["Verify"], "excludeRegs": ["Excluded"],
        })
        check_season(expected, expected == 1)

    # 可清理取决于已转移的源文件是否仍在使用，与当前集数规则无关。
    checked(set(session.api("GET", "/bangumis/cleanable")) == {"old", "current"}, "可清理标记丢失")
    with db:
        record = db.execute(
            """INSERT INTO file_transferred(origin_file,new_file,new_file_id,subscription_id,bangumi_name,season)
               VALUES('/dl/[old] Repeat - 01.mkv','/library/02.mkv','重复测试/1/2','old','重复测试',1)"""
        )
    checked(session.api("GET", "/bangumis/cleanable") == [], "已重新入库的源文件仍被标记为可清理")
    with db:
        db.execute("DELETE FROM file_transferred WHERE rowid=?", (record.lastrowid,))
    checked(set(session.api("GET", "/bangumis/cleanable")) == {"old", "current"}, "移除入库记录后未恢复可清理标记")

    task = server.torrents[torrent_hash(3)]
    task.update(progress=0.9, dlspeed=8192)
    rows = session.api("GET", "/bangumis/live/torrents")
    third = next(row for row in rows if row["hash"] == torrent_hash(3))
    checked(third["episode"] == 3 and third["progress"] == 0.9 and third["downloadSpeed"] == 8192,
            "重复读取文件时下载进度或速度未刷新")


def check_ready_magnet(session, server, db):
    names = [video(i) for i in range(1, 101)]
    db.execute("UPDATE torrents SET status='downloaded', file_names=? WHERE task_id='task-110'",
               ("|#".join(names),))
    db.commit()
    start = len(server.calls)
    page = session.api("GET", "/magnets?page=1&page_size=10&summary=true")
    ready = page["tasks"][0]
    checked(ready["taskID"] == "task-110" and ready["progress"] == 1
            and ready["downloadStatus"] == "downloaded", "清单就绪的任务须以本地完成状态为准")
    detail = session.api("GET", "/magnets/task-110")
    checked(detail["completedFiles"] == names and detail["progress"] == 1, "详情遗漏了已完成文件")
    checked(not any(torrent_hash(110) in hashes for _, hashes in server.calls[start:]),
            "清单就绪后不应查下载器")


def check_failed_downloads(session, server):
    for i in range(102, 110):
        server.torrents[torrent_hash(i)]["state"] = "error" if i % 2 else "missingFiles"
    try:
        page = session.api("GET", "/magnets?page=1&page_size=10&summary=true")
        checked(len(page["tasks"]) == 10, "错误任务被过滤")
        for item, i in zip(page["tasks"][1:-1], range(109, 101, -1)):
            checked(item["taskID"] == f"task-{i}" and item["downloadStatus"] == "downloadError"
                    and item["downloadStatusDetail"] == f"任务异常 {i}", "错误详情顺序错乱")
    finally:
        for i in range(102, 110):
            server.torrents[torrent_hash(i)]["state"] = "downloading"


def check_file_ownership(session, db):
    # 老记录可能含非规范路径。同一个源文件只要仍被任何项目使用，就不能提示清理。
    db.execute(
        """INSERT INTO file_transferred(origin_file,new_file,subscription_id,bangumi_name,season)
           VALUES('/dl/sub/../[old] Repeat - 01.mkv','/library/old.mkv','','其他项目',2)"""
    )
    db.execute(
        """INSERT INTO file_transferred(origin_file,new_file,subscription_id,bangumi_name,season)
           VALUES(?, '/library/magnet.mkv','','',0)""", (f"/dl/{video(1)}",)
    )
    db.commit()
    checked(session.api("GET", "/bangumis/cleanable") == [], "跨项目的活动源文件不能清理")
    task = session.api("GET", "/magnets/task-102")
    files = task["torrent"]["files"]
    checked(files[0]["linkFile"] == "/library/magnet.mkv" and not files[1]["linkFile"],
            "磁力详情的链接路径错配")
    page = session.api("GET", "/torrents/recent?page=1&page_size=20")
    by_hash = {row["hash"]: row for row in page["torrents"]}
    checked(page["total"] == len(by_hash) == 17 and by_hash[torrent_hash(1)]["episode"] == 1,
            "近期更新混入磁力任务、丢失种子或预览错误")
    checked(by_hash[torrent_hash(16)]["transferredEpisode"] == {"season": 1, "episode": 1}
            and "transferredEpisode" not in by_hash[torrent_hash(1)], "近期更新串用了其他订阅或磁力的记录")


def check_subtitle_dirs(session):
    with tempfile.TemporaryDirectory(prefix="verify-dirs-") as tmp:
        root = Path(tmp).resolve()
        (root / "a 空").mkdir()
        child = root / "b 字幕"
        (child / "nested").mkdir(parents=True)
        (child / "nested" / "ignored.ass").touch()
        for i in range(270):
            (child / f"{i}.ASS").touch()
        (child / "cover.png").touch()
        (root / "other.mkv").touch()
        (root / "test.srt").write_bytes(b"demo")
        data = session.api("GET", "/utils/dirs?" + urlencode({"path": str(root)}))
        checked([(d["name"], d["hasDir"], d["subtitleCount"]) for d in data["dirs"]] ==
                [("a 空", False, 0), ("b 字幕", True, 270)], "字幕目录计数、层级或排序不正确")
        checked(data["files"] == [{"name": "test.srt", "path": str(root / "test.srt"), "size": 4}],
                "字幕文件筛选或大小错误")


def check_logs(session):
    def entry(number):
        return json.dumps({"level": "INFO", "ts": number, "msg": f"示例TeSt{number}"},
                          separators=(",", ":"), ensure_ascii=False) + "\r\n"

    with (session.evidence / "app.log").open("a", encoding="utf-8") as log:
        log.write('\n{"level":"İNFO","ts":0,"msg":"İstanbul 300K 中文样本"}\n')
        log.write("\n" + entry(1) + "x" * (2 * 1024 * 1024) + "\n" + entry(2) + entry(3))
    for keyword in ("中文样本", "istanbul 300K"):
        match, = session.api("GET", "/logs?" + urlencode({"keyword": keyword, "level": "info"}))
        checked(match["msg"] == "İstanbul 300K 中文样本", "多语言日志匹配异常")
    query = urlencode({"level": "info", "keyword": "示例test", "offset": 1, "limit": 2})
    rows = session.api("GET", "/logs?" + query)
    checked([row["msg"] for row in rows] == ["示例TeSt2", "示例TeSt1"], "日志跨超长行检索或分页错误")


def check_aliases(session, server, db):
    # 旧种子的本地键可能含大写字母。下载器使用小写，写回必须保留原键。
    # 两个本地订阅共用大小写不同的历史键时，小写的已转移行优先。
    alias = torrent_hash(15).upper()
    db.execute(
        """INSERT INTO torrents(hash,subscription_id,status,path,name,file_names,rss_guid,created_at,updated_at)
           VALUES(?,'live','downloading','/dl','Another.mkv','','RSS alias',datetime('now'),datetime('now'))""",
        (alias,),
    )
    local_hash = torrent_hash(13).upper()
    db.execute("UPDATE torrents SET hash=? WHERE hash=?", (local_hash, torrent_hash(13)))
    db.commit()
    server.torrents[torrent_hash(15)].update(state="uploading", amount_left=0, progress=1)
    start = len(server.calls)
    rows = session.api("GET", "/bangumis/live/torrents")
    by_hash = {row["hash"]: row for row in rows}
    checked(alias not in by_hash, "冲突的键不能借用其他订阅的完成状态")
    checked(by_hash[local_hash]["progress"] == 13 / 20, "唯一历史键的进度缺失")
    session.api("GET", "/bangumis/live/episodes")
    session.api("GET", "/torrents/recent?page=1&page_size=50")
    files = session.api("GET", f"/torrents/{alias}/files")
    checked(not files and ("files", torrent_hash(15)) not in server.calls[start:],
            "订阅列表、剧集总览、近期更新或单种子预览借用了其他订阅的清单")
    unique = session.api("GET", f"/torrents/{local_hash}/files")
    checked([row["fileName"] for row in unique] == [f"/dl/{video(13)}"], "唯一历史键的清单缺失")
    try:
        session.api("POST", f"/torrents/{alias}/transfer")
    except RuntimeError as exc:
        checked(isinstance(exc.__cause__, HTTPError) and exc.__cause__.code == 400 and "清单" in str(exc),
                "空清单转移应明确提示用户等待")
    else:
        raise AssertionError("空清单转移不应成功")
    row = db.execute("SELECT status,file_names FROM torrents WHERE hash=?", (alias,)).fetchone()
    checked(row == ("downloading", ""), "空清单转移不应修改状态")


def check_monitor(session, server, db):
    alias, local_hash = torrent_hash(15).upper(), torrent_hash(13).upper()
    start = len(server.calls)
    for i in (13, 14, 15, 16):
        server.torrents[torrent_hash(i)].update(state="uploading", amount_left=0, progress=1)
    for _ in range(80):
        rows = dict(db.execute("SELECT hash,status FROM torrents"))
        if rows[local_hash] == "downloaded":
            break
        time.sleep(1)
    else:
        raise TimeoutError("监控没有落库")
    monitored = [h for action, hashes in server.calls if action == "monitor" for h in hashes]
    expected = [torrent_hash(i) for i in [*range(1, 16), 17, *range(101, 110)]]
    checked(rows[alias] == "downloading" and ("files", torrent_hash(15)) not in server.calls[start:],
            f"已转移种子的清单不能写到同哈希的其他订阅，实际状态 {rows[alias]}")
    checked(sorted(monitored) == expected, "监控必须使用标签且仅查询本地未完成的种子")
    checked(rows[torrent_hash(14)] == "downloading" and rows[torrent_hash(15)] == "transferred",
            "监控错误更新了无标签或已转移种子")
    checked(("files", torrent_hash(13)) in server.calls[start:], "下载器文件清单须按小写哈希查询")
    names, = db.execute("SELECT file_names FROM torrents WHERE hash=?", (local_hash,)).fetchone()
    checked(names == video(13), "完成清单必须只包含已选文件")
    verify.write_json(session.evidence / "monitor.json", {"status": rows, "files": names})


def instance(stack, evidence, handler=DownloadAPI):
    scratch = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="verify-downloads-"))).resolve()
    server = stack.enter_context(verify.ThreadingHTTPServer(("127.0.0.1", 0), handler))
    server.added = server.started = False
    server.calls, server.torrents = [], {}
    threading.Thread(target=server.serve_forever, daemon=True).start()
    stack.callback(server.shutdown)
    session = verify.start(scratch, evidence, f"http://127.0.0.1:{server.server_port}", stack)
    db = stack.enter_context(closing(sqlite3.connect(scratch / "app.db")))
    seed(db, server)
    return session, server, db


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("evidence", type=Path)
    parser.add_argument("--skip-monitor", action="store_true", help="跳过一分钟监控周期")
    args = parser.parse_args()
    proof = args.evidence.resolve()
    proof.mkdir(parents=True)
    with ExitStack() as stack:
        session, server, db = instance(stack, proof)
        check_lists(session, server)
        check_repeated_reads(session, server, db)
        print("PASS 重复读取同季文件、偏移与定位规则、跨组总览、实时可清理状态和下载进度", flush=True)
        check_file_ownership(session, db)
        check_ready_magnet(session, server, db)
        check_failed_downloads(session, server)
        check_subtitle_dirs(session)
        check_logs(session)
        check_aliases(session, server, db)
        print("PASS 订阅历史键、冲突的下载状态与预览文件隔离、空清单拒绝转移", flush=True)
        print("PASS 订阅文件、可清理标记、跨组重复、磁力分页与详情、RSS 去重、近期更新、跨项目文件归属、字幕目录与日志检索", flush=True)
        if not args.skip_monitor:
            check_monitor(session, server, db)
            print("PASS 下载监控、标签与已选文件落库", flush=True)
        verify.write_json(proof / "requests.json", server.calls)
