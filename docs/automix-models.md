# Models for smart transitions

Research for step 8 of smart transitions (#393, under #385): how Cloudy
should run the two networks the full tier needs, Beat This! for beats and
downbeats (#394) and HTDemucs for stems (#395), and how it gets them. No
code yet. Each recommendation says what it rests on: measured here, read in
Cloudy's code, or taken from Folia's notes (chthollyphile/folia-major,
`src/services/automix/MODELS.md`, AGPL-3.0), which are measurements on their
machines, not ours.

## What is decided already

- Models download on demand; they are not in the installer (2026-12-05).
- The build stays `CGO_ENABLED=0` (the CI sets it in `test.yml`).
- Smart transitions work without the models (steps 1 to 7); the models make
  the full tier. Without them, or where they cannot run, transitions stay
  at the tier without, and 歌曲过渡 says why.

## Recommendation in short

1. **Runtime: ONNX Runtime's C API, loaded with purego**, the way captions
   already load sherpa-onnx (`internal/speech`). Reuse the very
   `onnxruntime` library captions download, and add no second runtime.
2. **Run inference in a helper process**: Cloudy's own executable started
   with an analysis flag, one song at a time, quitting after a minute idle.
   Not in the player's process.
3. **CPU only at first.** No DirectML: Microsoft has it in sustained
   engineering, and the library captions use is a CPU build.
4. **Download** the models and, where captions have not, the runtime, from
   a release of nya-owo/cloudy, gzipped, each file checked against its
   SHA-256, through the 下载源 setting's sources.
5. **Budget**: threads a quarter of the cores (at least 1, at most 4); the
   helper at most about 600 MB while it works and nothing when idle; the
   player's process gains nothing.
6. **Platforms**: Windows x64 and arm64, macOS arm64 and x64, Linux x64 and
   arm64, as captions. What cannot run shows 设备不支持.

## 1. The runtime

### Candidates

| | purego + ONNX Runtime C API | A runtime of our own (Folia's MNN way) | Pure Go |
| --- | --- | --- | --- |
| cgo | none (purego, as `internal/speech`) | needs a native library we build per platform | none |
| What to download | `onnxruntime` (Windows x64 6.5 MB gzipped), already there for captions | a library per platform we compile | nothing |
| Effort | small: a session, tensors in and out | large: Folia hand-wrote the whole HTDemucs network in MNN | very large; slow without SIMD |
| Speed | ORT CPU, multithreaded | Folia: MNN with hand-written kernels, 3.2 to 3.8 s a 30 s window (M4) against ORT's 4.2 s | far slower |

ONNX Runtime with purego is the one that fits: Cloudy loads it already, and
both models exist as ONNX. MNN is faster per Folia, but only because Folia
wrote native kernels for three instruction sets; it is the thing to try if
ORT proves too slow, not the start.

### Reuse the captions' library

`internal/speech/natives.go` downloads `onnxruntime` beside sherpa-onnx's C
API for six platforms, from the release `sherpa-onnx-2.0.1`, signed on
macOS by the app's team (the hardened runtime loads no other). The ONNX
Runtime library exports `OrtGetApiBase`, from which the whole C API is
reached; nothing of sherpa-onnx is needed to use it. So:

- One copy of the runtime on disk, whichever feature downloads it first.
  Move the files out of the captions' folder into a shared one
  (`<data>/onnx/<version>/`) when this is built, keeping captions working.
- No new signing on macOS.
- Its version is sherpa-onnx's choice: the Windows x64 `onnxruntime.dll`
  of `sherpa-onnx-2.0.1` is ORT 1.28.2 (its file version, read
  2026-12-05); the other platforms' are to be checked when this is built.
  What matters for HTDemucs is that ORT before 1.25 refuses the graph's
  inverse one-sided DFT at shape inference, and ORT's macOS x64 Python
  wheels stop at 1.23 (both Folia, §2.4). Where a platform's ORT is older, take
  the STFT and inverse STFT out of the graph and do them in Go
  (`internal/beat/fft.go` has an FFT), as Folia's `htdemucs-v2.onnx` does
  with numpy; doing it everywhere keeps one graph for all.

If a later sherpa-onnx brings an ORT that breaks either model, pin the
runtime separately: the download code already handles a list of files per
platform.

### The memory trap

Folia ran HTDemucs under ORT at 2543 MB until it turned off
`enable_mem_reuse`, which brought it to 790 MB with identical output, and
halving the model's segment (their step ④) brought it to 483 MB. They found
that switch only in ORT's Python binding, not in the C API, and shipped a
cut-down Python for it before moving to MNN. Searching the C API's headers
turned up no such key either. What the C API has is `DisableCpuMemArena`
and `DisableMemPattern` on the session options, and
`session.use_device_allocator_for_initializers`. Whether those come close
is the first thing step 10 measures: peak working set of one 30 s window
with each, the halved-segment model, 4 threads. If none gets under about
800 MB, the helper process (below) is what keeps that from mattering:
whatever it peaks at goes back when it quits.

### GPU

Not at first:

- The `onnxruntime` captions use is the CPU build (`onnxruntime.dll` with
  only `onnxruntime_providers_shared.dll` beside it).
- DirectML is in sustained engineering: supported, no new work; Microsoft
  points new work to Windows ML, whose vendor providers want Windows 11 24H2
  and are installed by the system, not by us
  ([WindowsML](https://github.com/microsoft/WindowsML),
  [supported providers](https://learn.microsoft.com/windows/ai/new-windows-ml/supported-execution-providers)).
- Nothing here has a deadline the CPU misses: songs are analysed minutes
  before they end. Folia runs HTDemucs for transitions on the CPU too, and
  Beat This! on the CPU only where the GPU fails, at 0.4 to 0.7 s a chunk.

Revisit if measurements on low-end machines show the CPU too slow.

## 2. Where it runs: a helper process

Folia moved inference out of its main process because it froze for 30 to
45 s. Go does not freeze that way: a goroutine in a cgo-free call into ORT
holds one thread, and the UI and the audio go on. The reasons to leave the
player's process are others:

- **Memory comes back.** A process that quits returns everything; the
  Windows working set of one that stays does not shrink on its own, and
  ORT's C heap is outside Go's GC. See the trap above.
- **A crash is contained.** A fault in a native library, or running out of
  memory, ends the helper, not the music. The transition falls back to the
  tier without, and says so.
- **Its priority is its own.** The helper runs below normal priority, so
  that decoding and the UI always come first. Folia found Windows moves a
  minimised app's work to efficiency cores (12.7 s became 28.1 s); a helper
  at below-normal priority on purpose is a better known state than that.

How:

- The helper is Cloudy itself (`os.Executable()`) started with an analysis
  flag; nothing more to download or sign. It must exit before showing a
  window or touching the single-instance lock, the tray or the AI socket.
- Requests and results over stdin and stdout: a path of the song's whole
  download and the windows to analyse in; beats, downbeats and stems out.
  Stems are large (Folia keeps a 30 s window as Int16, 21 MB): the helper
  writes them to a file in the cache and answers with its path.
- One song at a time, in order of need: the next song's start, then this
  song's end. It quits after 60 s with nothing to do (Folia's release after
  a minute idle took its worker from 487 to 137 MB; reloading costs about
  0.5 s).
- The player never waits for it. A result that is late is not used; the
  transition is planned without it.

Beat This! is small enough (about 40 MB of weights) to run in the player's
process, but one place for both keeps one path to test, and the beat grid
is needed only minutes ahead.

## 3. Download

The captions' model download (`internal/speech/model.go`) is the pattern:
each file with its size and SHA-256, resumed where it stopped, a source that
stalls giving way to the next, gzipped natives checked before and after
unzipping. Differences:

- **Host**: assets of a release of nya-owo/cloudy (say `automix-models-1`),
  not Hugging Face: one place, mirrored the same way as updates. A model
  file replaced on a mirror loads and answers wrongly rather than failing
  (Folia, §6), which is why each is checked.
- **Sources**: the 下载源 setting (`UpdateSource`), which today only the
  updater follows. 自动 tries the release and then each of `updateMirrors`;
  a fixed choice keeps to it. The captions' download should follow it too.
- **Names carry versions** (`beat_this-final0-1.onnx`,
  `htdemucs-half-1.onnx`): a changed graph that older Cloudys cannot run
  gets a new name, so they keep the one they can (Folia renamed
  `htdemucs.onnx` to `htdemucs-v2.onnx` for this).
- **Size**, roughly: Beat This! final0 about 80 MB as fp32 ONNX (Folia's
  fp16 export is 41 MB); HTDemucs about 108 MB with fp16 weights and the
  halved segment (Folia's ④), the fp16 weights expanded when loaded. With
  the runtime, if captions did not bring it: about 200 MB to download.
- **Where**: beside the captions' model, under the app's data, removable
  from the settings as that one is.

### Which files

- **Beat This!**: CPJKU/beat_this, MIT (code; the checkpoints are published
  with it). There is no official ONNX; community exports of `final0` exist
  (for one, [ashudesai/songbird-models](https://huggingface.co/ashudesai/songbird-models),
  opset 14, within 2e-5 of PyTorch;
  [musetric/beat-this-onnx](https://huggingface.co/musetric/beat-this-onnx),
  the network only). Better to export it ourselves from the checkpoint with
  a script kept in `scripts/`, and check it against the official Python as
  Folia did (F = 1.0 on 30 songs). The mel front end (22050 Hz, n_fft 1024,
  hop 441, Slaney mel 30 to 11000 Hz, `log1p(1000x)`, chunks of 1500 frames)
  is a contract written in Go; a mistake in it does not fail, it gives a
  confident wrong grid.
- **HTDemucs**: Meta's htdemucs, MIT. The single-file four-stem ONNX with a
  transparent STFT and fp16 weights is third-party
  (itamiArika/htdemucs-int8-memory); Folia halved its segment with a
  numbers-only script (no PyTorch). Their script is AGPL-3.0, as Cloudy is,
  and can be ported with its origin in the header. Check the result as
  Folia did: four stems summed back to the mix, and a blind listen.

## 4. Budget

| | Folia measured | Target here |
| --- | --- | --- |
| HTDemucs, one 30 s window | ORT CPU 4 threads 4.2 s (M4); 483 MB peak with the halved segment and mem reuse off | under 15 s on a 4-core laptop; helper under about 600 MB |
| Beat This!, a 30 s chunk | CPU 0.4 to 0.7 s | under 2 s |
| Idle | worker 137 MB after releasing the model | helper gone: 0 |
| Threads | 4 for HTDemucs | `NumCPU/4`, from 1 to 4 |
| Cache | 4 stem windows of 21 MB | the same: the pair in use and the pair before |

Per transition that is two stem windows (this song's end, the next one's
start) and two beat chunks: at the target, well under a minute of
background work, started when the next song preloads (45 s ahead today,
`smartLead`), which is too late for stems. Analysis of the next song's start
must begin earlier: when it becomes next in the queue, or the moment the
current song's own window is done.

## 5. Platforms

| | Runtime | Notes |
| --- | --- | --- |
| Windows x64, arm64 | captions' `onnxruntime.dll` | arm64 untested on a device |
| macOS arm64, x64 | captions' `libonnxruntime.dylib`, signed by the team | Intel: mind the ORT version and the DFT (above) |
| Linux x64, arm64 | captions' `libonnxruntime.so` | never run on Linux yet (#64) |
| Others | none | 设备不支持 |

设备不支持 also where the helper cannot start, the runtime will not load, or
the first window takes too long (say over 60 s). That is decided once and
remembered until the next version, and the tier without stays.

## 6. Steps after this

1. Shared runtime folder; captions moved onto it, unchanged in behaviour.
2. The helper: start, request, answer, quit; a crash and a timeout tested.
3. Beat This! (#394): export script, Go front end, check against the
   official Python, then it replaces `profile.go`'s beats where present.
4. HTDemucs (#395): the halved model, measure memory with each C API
   option, then stems in the transition window.

## Open questions

- The memory under the C API, above: measured in step 10, not guessed.
- Whether the helper can share the player's decoded audio, rather than
  decode the song again. Decoding a 30 s window is cheap next to the
  network; start by decoding again.
- How long models take on the slowest machines listeners have. Collect it
  from the test builds: time a window, report it in the log.
