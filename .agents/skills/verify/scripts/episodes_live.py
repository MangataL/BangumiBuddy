#!/usr/bin/env python3
"""从真实蜜柑 RSS 下载单集并验收剧集管理。"""

import argparse
import base64
import hashlib
import json
import os
import re
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import xml.etree.ElementTree as ET
from contextlib import ExitStack
from dataclasses import dataclass
from http.cookiejar import CookieJar
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.error import URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPCookieProcessor, ProxyHandler, Request, build_opener, urlopen

from playwright.sync_api import expect, sync_playwright

from verify import ROOT, checked, start, stop, write_json

TITLE = "弹珠汽水瓶里的千岁同学"
TMDB_ID = 261343


@dataclass(frozen=True)
class Release:
    bangumi: int
    group_id: int
    group: str
    info_hash: str
    episode: int
    offset: int
    priority: int

    @property
    def rss(self):
        return f"https://mikanani.me/RSS/Bangumi?bangumiId={self.bangumi}&subgroupid={self.group_id}"


EARLY = Release(3774, 583, "ANi", "37a7f5b7b1d6cdd9b1296295ec376fb3460e29db", 13, 0, 10)
LATE = Release(4105, 583, "ANi", "f0b899aa62a9b6d6d5098f963da1213f854a5f48", 20, 0, 10)
OFFSET = Release(4105, 203, "桜都字幕组", "d8d0cc6b1117d85a7b0a6f62f57fe5084157d10c", 20, 13, 5)
RELEASES = (EARLY, LATE, OFFSET)


class Catalog(BaseHTTPRequestHandler):
    """无 TMDB Token 时只提供本场景所需的番剧元数据。"""

    def do_GET(self):
        if urlsplit(self.path).path != f"/3/tv/{TMDB_ID}":
            self.send_error(404)
            return
        response = {
            "id": TMDB_ID,
            "name": TITLE,
            "first_air_date": "2025-10-07",
            "number_of_seasons": 1,
            "seasons": [{"season_number": 1, "episode_count": 24, "air_date": "2025-10-07"}],
        }
        body = json.dumps(response).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(body)


def selected_item(release):
    with urlopen(release.rss, timeout=20) as response:
        items = ET.fromstring(response.read()).findall("./channel/item")
    selected = [
        item for item in items
        if urlsplit(item.findtext("link", "")).path.endswith("/" + release.info_hash)
    ]
    checked(len(selected) == 1, f"RSS 中找不到唯一条目 {release.info_hash}")
    item = selected[0]
    enclosure = item.find("enclosure")
    expected_file = f"{release.info_hash}.torrent"
    checked(Path(urlsplit(enclosure.attrib["url"]).path).name == expected_file, f"种子链接变化 {expected_file}")
    size = int(enclosure.attrib["length"])
    checked(0 < size < 320_000_000, f"单集大小超出验收范围 {size}")
    return {"rss": release.rss, "post": item.findtext("link"), "guid": item.findtext("guid"), "bytes": size}


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def connect_qbit(options):
    http = build_opener(ProxyHandler({}), HTTPCookieProcessor(CookieJar()))

    def qbit(route, form=None):
        body = urlencode(form).encode() if form is not None else None
        with http.open(Request(f"{options['host']}/api/v2/{route}", data=body), timeout=5) as response:
            return response.read().decode()

    reply = qbit("auth/login", {key: options[key] for key in ("username", "password")})
    checked(reply == "Ok.", "临时 qBittorrent 登录失败")
    return qbit


def start_qbit(executable, scratch, evidence, stack):
    profile = scratch / "qbit"
    config_dir = profile / "qBittorrent/config"
    config_dir.mkdir(parents=True)
    port, bt_port = free_port(), free_port()
    password = secrets.token_urlsafe(24)
    salt = secrets.token_bytes(16)
    key = hashlib.pbkdf2_hmac("sha512", password.encode(), salt, 100_000, dklen=64)
    credential = ":".join(base64.b64encode(value).decode() for value in (salt, key))
    config = rf"""[LegalNotice]
Accepted=true
[Meta]
MigrationVersion=8
[Network]
PortForwardingEnabled=false
[Preferences]
General\ExitConfirm=false
WebUI\Enabled=true
WebUI\Address=127.0.0.1
WebUI\UseUPnP=false
WebUI\Username=admin
WebUI\Password_PBKDF2="@ByteArray({credential})"
"""
    extension = "ini" if sys.platform in ("darwin", "win32") else "conf"
    (config_dir / f"qBittorrent.{extension}").write_text(config)
    log = stack.enter_context((evidence / "qbit-console.log").open("w"))
    process = subprocess.Popen(
        [executable, f"--profile={profile}", f"--webui-port={port}",
         f"--torrenting-port={bt_port}", "--confirm-legal-notice"],
        cwd=scratch, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
    )

    def close_qbit():
        stop(process)
        qbit_log = profile / "qBittorrent/data/logs/qbittorrent.log"
        if qbit_log.is_file():
            shutil.copyfile(qbit_log, evidence / "qbit.log")

    stack.callback(close_qbit)
    host = f"http://127.0.0.1:{port}"
    options = {"host": host, "username": "admin", "password": password}
    for _ in range(50):
        checked(process.poll() is None, f"qBittorrent 退出，请查看 {log.name}")
        try:
            qbit = connect_qbit(options)
        except URLError:
            time.sleep(0.2)
            continue
        print("qBittorrent", qbit("app/version"), flush=True)
        return options, qbit
    raise TimeoutError(f"qBittorrent Web API 未就绪，请查看 {log.name}")


def create_subscription(session, release, item):
    metadata = session.api("GET", "/bangumis/rss?" + urlencode({"rss_link": release.rss, "tmdb_id": TMDB_ID}))
    season = next((season for season in metadata["seasons"] if season["number"] == 1), None)
    checked(season is not None and season["episodeTotalNum"] >= 20, "番剧元数据应包含第一季第 20 集")
    checked(metadata["releaseGroup"] == release.group, f"RSS 发布组变化 {metadata['releaseGroup']}")
    escaped = re.sub(r"([\\.+*?()|\[\]{}^$])", r"\\\1", item["guid"])
    params = {"rssLink": release.rss, "includeRegs": ["^" + escaped + "$"]}
    preview = session.api("POST", "/bangumis/rss_match/preview", params)
    checked([row["guid"] for row in preview if row["match"]] == [item["guid"]], "应用应恰好匹配一条 RSS")
    subscription = session.api("POST", "/bangumis", params | {
        "season": 1, "tmdbID": TMDB_ID, "releaseGroup": release.group,
        "priority": release.priority, "episodeOffset": release.offset,
        "episodeTotalNum": season["episodeTotalNum"], "airWeekday": season["airWeekday"],
    })
    return subscription["subscriptionID"]


def torrents(qbit):
    return {torrent["hash"]: torrent for torrent in json.loads(qbit("torrents/info"))}


def wait_downloads(session, qbit, subscriptions, timeout):
    hashes = {release.info_hash for release in RELEASES}
    complete = {release.info_hash for release in (LATE, OFFSET)}
    deadline = time.monotonic() + timeout
    sync_deadline = None
    while True:
        active = torrents(qbit)
        checked(active.keys() <= hashes, f"发现计划外的下载 {active.keys() - hashes}")
        progress = {
            name: {key: row[key] for key in ("progress", "downloaded", "total_size", "dlspeed", "num_seeds", "state", "content_path")}
            for name, row in active.items()
        }
        write_json(session.evidence / "download-progress.json", progress)
        # 前半只需真实收到数据。两个后半版本下载完整后才验收入库和优先级。
        if (
            active.keys() == hashes
            and active[EARLY.info_hash]["downloaded"] > 0
            and all(active[info_hash]["progress"] == 1 for info_hash in complete)
        ):
            if sync_deadline is None:
                sync_deadline = time.monotonic() + 90
            overview = session.api("GET", f"/bangumis/{subscriptions[EARLY]}/episodes", record=False)
            files = [file for episode in overview["episodes"] for file in episode["files"]]
            if complete <= {file["torrentHash"] for file in files if file["torrentStatus"] == "downloaded"}:
                checked(all(row["downloaded"] > 0 for row in active.values()), "下载器必须记录实际下载字节")
                paths = {release: Path(active[release.info_hash]["content_path"]) for release in RELEASES}
                for release in (LATE, OFFSET):
                    checked(
                        paths[release].stat().st_size == active[release.info_hash]["total_size"],
                        f"下载完成的文件大小有误 {paths[release]}",
                    )
                write_json(session.evidence / "downloads-before-cleanup.json", progress)
                return paths
        status = ", ".join(
            f"{release.group} S01E{release.episode} {progress[release.info_hash]['progress']:.1%}"
            for release in RELEASES if release.info_hash in progress
        )
        print("下载与同步", status, flush=True)
        remaining = (sync_deadline or deadline) - time.monotonic()
        if remaining <= 0:
            break
        time.sleep(min(10, remaining))
    write_json(session.evidence / "trackers.json", {
        release.info_hash: json.loads(qbit(f"torrents/trackers?hash={release.info_hash}"))
        for release in RELEASES if release.info_hash in torrents(qbit)
    })
    raise TimeoutError("下载或应用同步超时，详情见 download-progress.json 和 trackers.json")


def verify_ui(session, qbit, subscriptions, paths, channel):
    def episode_state(name):
        data = session.api("GET", f"/bangumis/{subscriptions[LATE]}/episodes")
        write_json(session.evidence / f"{name}.json", data)
        return data

    def require_link(state, release):
        file = next(
            file for episode in state["episodes"] if episode["episode"] == release.episode
            for file in episode["files"] if file["torrentHash"] == release.info_hash
        )
        checked(file["effectiveStatus"] == "active", f"{release.group} E{release.episode} 未生效")
        link = Path(file["linkName"])
        checked(link.is_relative_to(session.state["library"]) and link.samefile(paths[release]), f"入库硬链接异常 {link}")
        return link

    def require_cleanup(removed, *releases):
        expected = {release.info_hash for release in releases}
        for _ in range(40):
            if torrents(qbit).keys() == expected and not paths[removed].exists():
                return
            time.sleep(0.5)
        raise AssertionError(f"qBittorrent 应清理 {paths[removed]}，并保留任务 {expected}")

    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(channel=channel)
        page = browser.new_page(viewport={"width": 1440, "height": 1000}, locale="zh-CN")

        def screenshot(name):
            page.screenshot(path=session.evidence / f"{name}.png", animations="disabled")

        try:
            page.goto(session.state["url"])
            page.get_by_label("用户名").fill("admin")
            page.locator("#password").fill("admin123")
            page.get_by_role("button", name="登录", exact=True).click()
            expect(page.get_by_text("可清理", exact=True)).to_be_visible()
            screenshot("01-可清理")
            page.get_by_text(TITLE, exact=True).click()
            page.get_by_role("button", name="剧集管理").click()
            expect(page.get_by_role("columnheader", name=re.compile(r"ANi"))).to_have_count(1)
            expect(page.get_by_text(re.compile(r"2\s*个订阅"))).to_be_visible()
            for release in (OFFSET, LATE):
                page.get_by_role("button", name=f"转移 {paths[release].name}", exact=True).click()
                expect(page.get_by_label(f"{release.group} S01E{release.episode} 生效", exact=True)).to_be_visible(timeout=30_000)
                require_link(episode_state(f"transferred-{release.group}"), release)
            state = episode_state("02-transferred")
            checked([episode["episode"] for episode in state["episodes"]] == [13, 20], "剧集矩阵应只有 E13、E20")
            checked(state["duplicateEpisodeCount"] == 1, "应只有 E20 重复")
            late_link = require_link(state, LATE)
            expect(page.get_by_label("桜都字幕组 S01E20 重复", exact=True)).to_be_visible()
            screenshot("02-两段订阅与跨组重复")
            page.get_by_text("仅看重复 (1)", exact=True).click()
            expect(page.get_by_text("S01E13", exact=True)).to_have_count(0)
            screenshot("03-仅看重复")
            page.get_by_role("button", name=f"删除 {paths[OFFSET].name}", exact=True).click()
            page.get_by_role("menuitem", name="删除源文件与媒体库文件", exact=True).click()
            expect(page.get_by_label("桜都字幕组 S01E20 重复", exact=True)).to_have_count(0)
            expect(page.get_by_label("ANi S01E20 生效", exact=True)).to_be_visible()
            after_file = episode_state("04-after-single-delete")
            checked(after_file["duplicateEpisodeCount"] == 0, "删掉跨组副本后应清除重复计数")
            require_cleanup(OFFSET, EARLY, LATE)
            require_link(after_file, LATE)
            screenshot("04-删除重复副本")

            page.get_by_role("button", name="删除 ANi 订阅", exact=True).click()
            expect(page.get_by_role("menuitem", name="删除 E20 · 优先级:10", exact=True)).to_be_visible()
            screenshot("05-按集数删除订阅")
            page.get_by_role("menuitem", name="删除 E13 · 优先级:10", exact=True).click()
            dialog = page.get_by_role("alertdialog")
            expect(dialog.get_by_text("ANi (E13)", exact=True)).to_be_visible()
            dialog.get_by_text("同时删除已下载的文件", exact=True).click()
            screenshot("06-确认删除前半")
            dialog.get_by_role("button", name="确认删除", exact=True).click()
            expect(page.get_by_text("S01E13", exact=True)).to_have_count(0)
            expect(page.get_by_label("ANi S01E20 生效", exact=True)).to_be_visible()
            after_group = episode_state("07-after-subscription-delete")
            checked(
                {group["subscriptionID"] for group in after_group["releaseGroups"]} == {subscriptions[LATE], subscriptions[OFFSET]},
                "应只删除选中的前半订阅",
            )
            require_cleanup(EARLY, LATE)
            checked(late_link == require_link(after_group, LATE), "后半媒体库链接应保留")
            checked(
                not any(card["hasDuplicateEpisodes"] for card in session.api("GET", "/bangumis/base")),
                "卡片应清除可清理角标",
            )
            screenshot("07-后半订阅保留")
        except Exception:
            screenshot("failure")
            raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("evidence", type=Path)
    parser.add_argument("--qbittorrent", default="/Applications/qBittorrent.app/Contents/MacOS/qbittorrent")
    parser.add_argument("--browser-channel", default="chrome")
    parser.add_argument("--timeout", type=int, default=600)
    args = parser.parse_args()
    evidence = args.evidence.resolve()
    evidence.mkdir(parents=True, exist_ok=False)
    items = {release: selected_item(release) for release in RELEASES}
    write_json(evidence / "selected-releases.json", list(items.values()))
    token = os.environ.get("TMDB_TOKEN") or None
    write_json(evidence / "run.json", {"tmdb": "live" if token else "local-catalog", "downloads": "qBittorrent"})
    with tempfile.TemporaryDirectory(prefix="bangumi-live-") as tmp, ExitStack() as stack:
        scratch = Path(tmp).resolve()
        downloader, qbit = start_qbit(args.qbittorrent, scratch, evidence, stack)
        catalog = stack.enter_context(ThreadingHTTPServer(("127.0.0.1", 0), Catalog))
        threading.Thread(target=catalog.serve_forever, daemon=True).start()
        stack.callback(catalog.shutdown)
        session = start(
            scratch, evidence, f"http://127.0.0.1:{catalog.server_port}", stack,
            downloader=downloader, tmdb_token=token,
        )
        subscriptions = {release: create_subscription(session, release, items[release]) for release in RELEASES}
        # 错开 HTTP 触发，实际下载在 qBittorrent 中并行进行。
        for subscription_id in subscriptions.values():
            session.api("POST", f"/bangumis/{subscription_id}/download")
        paths = wait_downloads(session, qbit, subscriptions, args.timeout)
        verify_ui(session, qbit, subscriptions, paths, args.browser_channel)
    print(f"PASS {evidence}", flush=True)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    main()
