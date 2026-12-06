// Package beat finds the beats in a recording: where each one falls, and
// how fast the music is going.
//
// The beats come from the sound's onsets: the recording is taken in short
// windows a hundredth of a second apart, each window's loudness measured in
// forty bands of pitch, and the rises from one window to the next added up.
// Music beats where that rises.
//
// How far apart the beats are is found by how well those rises line up with
// themselves a given distance later, weighed towards a tempo near 130, which
// is what keeps a track at 140 from being read as one at 70. Where the beats
// fall is then chosen all at once, over a window of the sound, as the run of
// beats catching the most onset strength while staying near a beat apart — so
// a few bars of silence do not throw the beat off.
//
// What it is good at and what it is not: a recording made to a grid comes back
// right, and one that speeds up or slows down as a band does is followed. A
// recording in free time is not, and says so through Live.Confidence. Nothing
// here hears a time signature, so the beats in a bar are told to it rather
// than found.
//
// This is the beat tracking of github.com/marrasen/gunim/audio/beat at
// v0.0.0-20261128144609-99e7d4921321, copied in whole but for the batch scan
// (Scan, Result, Find and the tempo map made from it), which Cloudy does not
// use: it follows what plays, with Live. The FFT it needs is copied from the
// same module (audio/fft.go), and the sample rate is passed in rather than
// taken from the package.
package beat
