// Opens an NCBL file with Node's own ChaCha20 (OpenSSL) and Zstandard, for
// TestNCBLNodeOpens: node ncbl-decode.mjs <file> <key hex>. Prints the meta
// and the body, as JSON.
import { readFileSync } from 'node:fs'
import { createDecipheriv } from 'node:crypto'
import { zstdDecompressSync } from 'node:zlib'

const [file, keyHex] = process.argv.slice(2)
const b = readFileSync(file)
if (b.toString('latin1', 0, 4) !== 'NCBL') throw new Error('no magic')
const headerLen = b.readUInt16LE(8)
const uuid = b.subarray(10, 26)
const wrapped = b.subarray(26, 58)
const first = b.readUInt32LE(58), last = b.readUInt32LE(62), framesLen = b.readUInt32LE(66)
const iv = Buffer.alloc(16)
iv.writeUInt32LE(uuid.readUInt32LE(12) >>> 2, 0)
uuid.copy(iv, 4, 0, 12)
const open = (key, data) => createDecipheriv('chacha20', key, iv).update(data)
if (b.readUInt16LE(70) !== 0x4343) throw new Error('no meta block')
const metaLen = b.readUInt16LE(72)
if (74 + metaLen !== headerLen) throw new Error('header length')
const meta = open(wrapped, b.subarray(74, 74 + metaLen)).toString()
if (b.length !== headerLen + framesLen) throw new Error('frames length')
const key = Buffer.from(keyHex, 'hex')
const parts = []
let off = headerLen, seq = first
while (off < b.length) {
  const n = b.readUInt16LE(off)
  if (b.readUInt32LE(off + 2) !== seq) throw new Error('sequence')
  parts.push(open(key, b.subarray(off + 6, off + 6 + n)))
  off += 6 + n
  seq++
}
if (seq - 1 !== last) throw new Error('last frame')
const body = zstdDecompressSync(Buffer.concat(parts)).toString('latin1')
process.stdout.write(JSON.stringify({ meta, body }))
