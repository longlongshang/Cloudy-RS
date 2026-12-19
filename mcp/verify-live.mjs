import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { readFile } from "node:fs/promises";
import { createInterface } from "node:readline";
import { setTimeout as wait } from "node:timers/promises";

// Runs the installed server on this worktree, with an isolated, signed-out
// Cloudy: node verify-live.mjs [path to cloudy-dev-mcp.exe]
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
const root = dirname(dirname(fileURLToPath(import.meta.url)));
const command = process.argv[2] ?? join(process.env.LOCALAPPDATA, "cloudy-dev-mcp", "cloudy-dev-mcp.exe");
const args = ["-root", root, "-go", process.env.CLOUDY_GO ?? "go", "-gowork", process.env.CLOUDY_GOWORK ?? "auto", "serve"];
const child = spawn(command, args, { stdio: ["pipe", "pipe", "inherit"] });
const lines = createInterface({ input: child.stdout })[Symbol.asyncIterator]();
const timeout = setTimeout(() => child.kill(), 600_000);
let sequence = 0;

function send(message) {
  child.stdin.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
}

async function call(method, params) {
  const id = ++sequence;
  send({ id, method, params });
  for (;;) {
    const line = await lines.next();
    assert.ok(!line.done, "MCP closed while awaiting " + method);
    const reply = JSON.parse(line.value);
    if (reply.id !== id) continue;
    assert.ok(!reply.error, JSON.stringify(reply.error));
    return reply.result;
  }
}

async function tool(name, args = {}) {
  const response = await call("tools/call", { name, arguments: args });
  assert.ok(!response.isError, name + " " + response.content?.[0]?.text);
  return response.structuredContent;
}

async function until(read, predicate, explanation, maxMs = 8000) {
  const deadline = Date.now() + maxMs;
  let result;
  do {
    result = await read();
    if (predicate(result)) return result;
    await wait(150);
  } while (Date.now() < deadline);
  assert.fail(explanation + ": " + JSON.stringify(result).slice(0, 3000));
}

const app = (action, args = {}) => tool("app_action", { action, ...args });
const input = (action, args = {}) => tool("ui_input", { action, ...args });
const state = () => tool("app_state");
const readNodes = (query = "") => tool("ui_inspect", { query, limit: 180 });

try {
  const init = await call("initialize", {
    protocolVersion: "2025-11-25", capabilities: {}, clientInfo: { name: "cloudy-live-test", version: "1" }
  });
  assert.equal(init.serverInfo.version, "0.3.0");
  send({ method: "notifications/initialized" });
  const { tools } = await call("tools/list", {});
  assert.deepEqual(tools.map(({ name }) => name).sort(), [
    "app_action", "app_session", "app_state", "capture_scene", "run_checks",
    "ui_capture", "ui_input", "ui_inspect", "workspace_info"
  ]);

  const session = await tool("app_session", { action: "start", profile: "isolated" });
  assert.ok(session.connected && session.app.isolated && session.app.pid);
  console.log("Isolated Cloudy process:", session.app.pid, session.app.version, session.directory);
  assert.equal(session.app.rust_core, true, "Build Cloudy-RS first to test the Rust core in the live app");
  console.log("Cloudy-RS native library loaded");
  // The commands and pages come from Cloudy, so a newer one needs no new server.
  const names = session.app.actions.map(x => x.name);
  assert.ok(names.includes("next") && names.includes("open_song_recognition"), "hello did not list the commands: " + names);
  assert.ok(session.app.actions.every(x => x.about), "a command came without a description");
  assert.ok(session.app.pages.includes("home") && session.app.pages.includes("week"), "hello did not list the pages");
  await assert.rejects(app("no_such_command"), /this Cloudy has: .*navigate/, "an unknown command was not refused with the list");
  console.log("Commands and pages from Cloudy:", names.length, session.app.pages.length);
  const first = await state();
  assert.equal(first.signed_in, false);
  // Silent and out of sight unless asked: hidden in the tray, muted.
  assert.ok(first.windows.some(w => w.name === "main" && !w.visible), "isolated Cloudy should start hidden");
  assert.equal(first.volume, 0);
  const bad = await call("tools/call", { name: "ui_input", arguments: { action: "click", point: { x: -5, y: 0 } } });
  assert.ok(bad.isError);
  const gear = r => r.nodes.find(n => n.label === "设置" && n.role === "button" && !n.offscreen);
  const home = await until(() => readNodes("设置"), gear, "settings button was not visible");
  await input("click", { element: gear(home).id });
  const settings = await until(state, s => s.settings, "pointer click did not open Settings");
  assert.equal(settings.page, "home");
  const field = r => r.nodes.find(n => n.role === "text_field" && n.label === "搜索设置" && !n.offscreen);
  const before = await until(() => readNodes("搜索设置"), field, "settings search field did not appear");
  await input("click", { element: field(before).id });
  await input("type", { text: "高刷新率" });
  await until(() => readNodes("搜索设置"), r => field(r)?.value === "高刷新率", "Unicode input did not reach Settings search");
  await input("key", { key: "a", mods: ["ctrl"] });
  await input("key", { key: "Backspace" });
  await until(() => readNodes("搜索设置"), r => field(r) && !field(r).value, "keyboard did not clear settings search");
  console.log("Live control tree, element click, Unicode text and keyboard verified");

  const appearance = r => r.nodes.find(n => n.label === "设置分类：外观" && !n.offscreen);
  const categories = await until(() => readNodes("设置分类：外观"), appearance, "appearance category not found");
  await input("activate", { element: appearance(categories).id });
  const scroller = r => r.nodes.find(n => n.role === "scroll" && n.label === "外观设置项" && !n.offscreen);
  const tree = await until(readNodes, scroller, "no visible large Settings scroll area");
  const scroll = scroller(tree);
  const [x, y, w, h] = scroll.bounds;
  const visibleInside = nodes => nodes.filter(n => !n.offscreen && n.label && n.bounds[0] >= x &&
    n.bounds[0] < x+w && n.bounds[1] > y+15 && n.bounds[1] < y+h-15);
  const beforeScroll = new Map(visibleInside(tree.nodes).map(n => [n.id, n.bounds[1]]));
  await input("scroll", { point: { x: x+w*0.55, y: y+h*0.55 }, dy: 650 });
  await until(readNodes, r => {
    const visible = visibleInside(r.nodes);
    return visible.some(n => beforeScroll.has(n.id) && Math.abs(beforeScroll.get(n.id)-n.bounds[1]) > 25) ||
      [...beforeScroll.keys()].some(id => !visible.some(n => n.id === id));
  }, "scrolling did not move Settings content");
  // A finger dragged down the page scrolls it back up, as on a
  // touchscreen (the wheel left it at the end), and presses nothing on
  // the way.
  const beforeSwipe = await readNodes();
  const swiped = new Map(visibleInside(beforeSwipe.nodes).map(n => [n.id, n.bounds[1]]));
  await input("swipe", { path: [0.35, 0.45, 0.55, 0.65, 0.75].map(r => ({ x: x+w*0.55, y: y+h*r })) });
  await until(readNodes, r => {
    const visible = visibleInside(r.nodes);
    return visible.some(n => swiped.has(n.id) && n.bounds[1]-swiped.get(n.id) > 25) ||
      [...swiped.keys()].some(id => !visible.some(n => n.id === id));
  }, "a finger swipe did not scroll Settings content");
  assert.equal((await state()).settings, true, "the swipe left Settings");
  console.log("Settings scroll and finger swipe verified");

  // The update channels, on Windows, where previews are made.
  if (process.platform === "win32") {
    const about = r => r.nodes.find(n => n.label === "设置分类：关于" && !n.offscreen);
    await input("activate", { element: about(await until(() => readNodes("设置分类：关于"), about, "about category not found")).id });
    await until(() => readNodes("预览版"), r => r.nodes.some(n => n.label === "预览版"), "no update channel in Settings");
    console.log("Update channels verified");
  }

  await app("navigate", { page: "downloads" });
  assert.equal((await state()).page, "downloads");
  await app("play_sample");
  const playing = await until(state, s => s.ready && s.playing && s.position_ms > 150, "sample audio did not start");
  assert.equal(playing.queue_count, 2);
  assert.equal(playing.track.local, true);
  await app("open_now_playing");
  await until(state, s => s.now_playing, "Now Playing did not open");
  await app("pause");
  await until(state, s => s.ready && !s.playing, "player did not pause");
  await app("seek", { position_ms: 10000 });
  await until(state, s => Math.abs(s.position_ms-10000) < 900 && !s.playing, "paused seek did not land");
  const progress = r => r.nodes.find(n => n.label === "播放进度" && n.role === "slider" && !n.offscreen);
  // Now Playing calms after the pointer stands still for 3 s: its controls
  // fold away and the first press only wakes it (np_calm.go). Move over it
  // as a hand would, then wait for the bar to hold still before aiming.
  const awake = async () => {
    await input("move", { point: { x: 300, y: 300 } });
    await input("move", { point: { x: 320, y: 320 } });
    let lastBounds = "";
    return until(async () => ({ s: await state(), r: await readNodes("播放进度") }), ({ s, r }) => {
      // The player bar's own progress bar goes as Now Playing grows open.
      const bars = r.nodes.filter(n => n.label === "播放进度" && n.role === "slider" && !n.offscreen);
      const bounds = bars.length === 1 ? JSON.stringify(bars[0].bounds) : "";
      const settled = !s.now_playing_calm && bounds && bounds === lastBounds;
      lastBounds = bounds;
      return settled;
    }, "Now Playing did not wake with a still progress bar");
  };
  const nowPlaying = (await awake()).r;
  const [barX, barY, barW, barH] = progress(nowPlaying).bounds;
  await input("drag", { path: [0.23, 0.35, 0.5, 0.65].map(r => ({ x: barX+barW*r, y: barY+barH/2 })) });
  await until(state, s => s.position_ms > 24000 && s.position_ms < 34000, "drag did not seek on the live progress bar");
  // A finger on the bar drags it as the mouse does, rather than scrolling.
  await awake();
  await input("swipe", { path: [0.6, 0.45, 0.3, 0.15].map(r => ({ x: barX+barW*r, y: barY+barH/2 })) });
  await until(state, s => s.position_ms > 2000 && s.position_ms < 13000, "a finger swipe did not seek on the live progress bar");
  await app("set_volume", { volume: 0.04 });
  assert.equal((await state()).volume, 0.04);
  await app("set_volume", { volume: 0 });
  await app("open_queue");
  assert.equal((await state()).queue_open, true);
  const nextSong = r => r.nodes.find(n => n.role === "button" && n.label === playing.queue[1].name && !n.offscreen);
  const queueView = await until(() => readNodes(playing.queue[1].name), nextSong, "second song was not visible");
  await input("right_click", { element: nextSong(queueView).id });
  const menuItem = r => r.nodes.some(n => n.label === "复制文件路径" && !n.offscreen);
  await until(() => readNodes("复制文件路径"), menuItem, "queue right click did not open the context menu");
  await input("key", { key: "Escape" });
  await until(() => readNodes("复制文件路径"), r => !menuItem(r), "Escape did not close the context menu");
  // A finger held on the row opens the same menu, as press and hold
  // right-clicks on a touchscreen.
  // A right click within 300 ms of a menu closing only closes it (1.3.12),
  // and a calm Now Playing (the finger lifted is the pointer gone) folds
  // the queue away: wake it first.
  await wait(400);
  await awake();
  const held = await until(() => readNodes(playing.queue[1].name), nextSong, "second song was not visible");
  await input("long_press", { element: nextSong(held).id });
  await until(() => readNodes("复制文件路径"), menuItem, "a long press on a queue row did not open the context menu");
  await input("key", { key: "Escape" });
  await until(() => readNodes("复制文件路径"), r => !menuItem(r), "Escape did not close the long-pressed menu");
  console.log("Live playback, pause, direct seek, pointer and finger drag, volume, queue right-click and long press verified");

  const screenshot = await call("tools/call", { name: "ui_capture", arguments: { preview: true } });
  assert.ok(!screenshot.isError, screenshot.content?.[0]?.text);
  const { path, width, height } = screenshot.structuredContent;
  assert.ok(width >= 880 && height >= 580);
  assert.ok(screenshot.content.some(c => c.type === "image" && c.mimeType === "image/png"));
  assert.equal((await readFile(path)).subarray(0, 8).toString("hex"), "89504e470d0a1a0a");
  console.log("Live PNG:", width, height, path);
  await app("next");
  await until(state, s => s.ready && s.track?.id !== playing.track.id, "next did not switch to another track");
  await app("previous");
  await until(state, s => s.ready && s.track?.id === playing.track.id, "previous did not return to first track");
  await app("play_queue_item", { index: 1 });
  await until(state, s => s.ready && s.track?.id === playing.queue[1].id, "queue index did not select second track");
  await app("pause");
  await app("set_desktop_lyrics", { enabled: true });
  const inWindow = (name, visible = true) => s => s.windows.some(w => w.name === name && w.visible === visible);
  await until(state, inWindow("lyrics"), "desktop lyrics window did not open");
  const lyricWindow = await tool("ui_capture", { window: "lyrics" });
  assert.ok(lyricWindow.width > 100 && lyricWindow.height > 40);
  await app("set_desktop_lyrics", { enabled: false });
  await until(state, s => !inWindow("lyrics")(s), "desktop lyrics window did not close");
  await app("close_now_playing");
  // Out of sight, Now Playing folds away only as frames are drawn, one a
  // read: until it is gone, its buttons lie over the top bar's (its full
  // screen button over the settings button the background checks press).
  await until(() => readNodes("全屏"), r => !r.nodes.some(n => n.label?.startsWith("全屏")), "Now Playing did not fold away");
  // 听歌识曲 (Windows): its dialog opens and closes; recording is never started here.
  if (process.platform === "win32") {
    await app("open_song_recognition");
    assert.equal((await state()).song_recognition, true);
    await until(() => readNodes("开始识曲"), r => r.nodes.some(n => n.label === "开始识曲" && !n.offscreen), "song recognition dialog did not show its start button");
    await until(() => readNodes("识曲记录"), r => r.nodes.some(n => n.label === "识曲记录" && !n.offscreen), "song recognition dialog did not offer its records");
    await app("close_song_recognition");
    await until(state, s => !s.song_recognition, "song recognition dialog did not close");
    console.log("Song recognition dialog verified");
  }
  // 一起听: signed out, its commands say what they need, and nothing
  // reaches NetEase. A room needs two real accounts, tried by hand.
  {
    const listed = session.app.actions.map(x => x.name);
    for (const name of ["together_open", "together_create", "together_join", "together_leave"]) {
      assert.ok(listed.includes(name), name + " is not listed");
    }
    await assert.rejects(app("together_create"), /signed-in/, "together_create ran signed out");
    await assert.rejects(app("together_join", { args: { link: "https://st.music.163.com/listen-together/share/?roomId=a&inviterId=1" } }), /signed-in/, "together_join ran signed out");
    await assert.rejects(app("together_leave"), /not in a 一起听 room/, "together_leave ran outside a room");
    assert.equal((await state()).together, undefined, "a signed-out Cloudy showed a room");
    console.log("一起听 commands verified signed out");
  }
  // An album's 下载, and a batch's 下载 asking first how many of the songs
  // are on the disk (#86); cancelling the dialog keeps the choice. Nothing
  // is downloaded here.
  {
    const byLabel = (r, label) => r.nodes.find(n => n.label === label && !n.offscreen);
    const barButton = (r, label) => r.nodes.find(n => n.label === label && n.parent === -1 && !n.offscreen);
    await app("navigate", { page: "album", id: 74265645 });
    const head = await until(() => readNodes("批量操作"), r => byLabel(r, "批量操作"), "album page did not show 批量操作", 20000);
    assert.ok((await readNodes("下载")).nodes.some(n => n.role === "button" && ["下载", "下载中", "已下载"].includes(n.label) && n.parent !== -1), "album page has no 下载 button");
    // The album's comments come out beside its songs, and go back.
    const social = await readNodes("评论");
    await input("click", { element: social.nodes.find(n => n.role === "button" && n.label === "评论" && n.parent !== -1 && !n.offscreen).id });
    const drawer = await until(() => readNodes("收起评论"), r => byLabel(r, "收起评论"), "the album's comments did not come out");
    await input("click", { element: byLabel(drawer, "收起评论").id });
    await until(() => readNodes("收起评论"), r => !byLabel(r, "收起评论"), "the album's comments did not go back");
    await input("click", { element: byLabel(head, "批量操作").id });
    const all = await until(() => readNodes("全选"), r => barButton(r, "全选"), "batch bar did not show 全选");
    await input("click", { element: barButton(all, "全选").id });
    const bar = await until(() => readNodes("下载"), r => barButton(r, "下载"), "batch bar did not show 下载");
    await input("click", { element: barButton(bar, "下载").id });
    const dialog = await until(() => readNodes(""), r => byLabel(r, "下载选中的歌曲") && byLabel(r, "未下载"), "batch download did not ask first");
    // Signed out, no song may download: then it only says so (知道了).
    await input("click", { element: (byLabel(dialog, "取消") ?? byLabel(dialog, "知道了")).id });
    await until(() => readNodes(""), r => barButton(r, "取消全选") && !byLabel(r, "下载选中的歌曲"), "cancelling the download dialog dropped the choice");
    await input("click", { element: barButton(await readNodes("取消"), "取消").id });
    console.log("Album comments, download and batch download dialog verified");
  }
  await app("open_mini");
  await until(state, s => inWindow("mini")(s) && inWindow("main", false)(s), "mini window did not replace the main window");
  const mini = await tool("ui_inspect", { window: "mini", limit: 80 });
  assert.ok(mini.nodes.length > 0);
  // Its gear opens its panel, a window of its own beside it (2026-12-01).
  const miniGear = r => r.nodes.find(n => n.label === "迷你窗口设置" && n.role === "button");
  const withGear = await until(() => tool("ui_inspect", { window: "mini", query: "迷你窗口设置", limit: 20 }), miniGear, "mini window has no gear");
  await input("click", { window: "mini", element: miniGear(withGear).id });
  await until(state, inWindow("mini-panel"), "mini window panel did not open");
  const panel = await tool("ui_inspect", { window: "mini-panel", query: "固定在桌面", limit: 40 });
  assert.ok(panel.nodes.some(n => n.label === "固定在桌面"), "mini window panel has no 固定在桌面");
  await app("close_mini");
  await until(state, s => inWindow("main")(s) && !inWindow("mini")(s) && !inWindow("mini-panel")(s), "main window did not return from Mini mode");
  console.log("Mini and desktop lyrics windows verified");

  // Out of sight: hidden to the tray, then minimized, the window still
  // reads, takes input and draws.
  for (const how of ["hide", "minimize"]) {
    await app(how);
    await until(state, s => s.windows.some(w => w.name === "main" && (how === "hide" ? !w.visible : w.minimized)), how + " did not take");
    const gearOut = await until(() => readNodes("设置"), gear, "settings button not readable while " + how);
    await input("click", { element: gear(gearOut).id });
    await until(state, s => s.settings, "click did not open Settings while " + how);
    const shot = await tool("ui_capture", {});
    assert.ok(shot.width >= 880 && shot.height >= 580, how + " capture is " + shot.width + "x" + shot.height);
    await app("close_settings");
    await app("restore");
    await until(state, s => s.windows.some(w => w.name === "main" && w.visible && !w.minimized), "restore after " + how);
    console.log("Background (" + how + "): inspect, click and capture verified", shot.path);
  }
  assert.equal((await tool("app_session", { action: "stop" })).connected, false);
  assert.equal((await tool("app_session", { action: "status" })).connected, false);
  console.log("Next, previous, queue selection, and process shutdown verified");
} finally {
  clearTimeout(timeout);
  child.stdin.end();
}
