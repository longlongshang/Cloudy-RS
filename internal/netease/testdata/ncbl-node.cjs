// Makes ncbl-node.json: NCBL files from NeteaseCloudMusicApiEnhanced's
// util/ncbl.js, with fixed random parts. node ncbl-node.cjs <api-enhanced>/util/ncbl.js
const path = process.argv[2]
const src = require('fs').readFileSync(path, 'utf8').replace("require('axios')", '{}').replace("require('./config.json')", '{APP_CONF:{}}')
const m = { exports: {} }
new Function('require', 'module', 'exports', src)(require, m, m.exports)
const { encryptNCBL, rsaWrap, chacha20 } = m.exports
const out = []
for (const [i, body] of [['a', 'x'], ['b', '1765112345\x01_pld\x01{"id":"1","time":42}\n'], ['c', 'y'.repeat(70000)]]) {
  const keyA = Buffer.alloc(32, 0); for (let j = 0; j < 32; j++) keyA[j] = (j * 37 + i.charCodeAt(0)) & 0xff
  const uuid = Buffer.alloc(16); for (let j = 0; j < 16; j++) uuid[j] = (j * 11 + 5) & 0xff
  if (i === 'c') keyA[0] = 0xff
  const meta = '{"MUSIC_U":"u","os":"pc"}'
  const key = Buffer.from(keyA)
  const file = encryptNCBL(meta, body, { keyA: Buffer.from(keyA), uuid, baseSeq: 0x1234 })
  out.push({ name: i, key: key.toString('hex'), uuid: uuid.toString('hex'), seq: 0x1234, meta, bodyLen: body.length, bodySha: require('crypto').createHash('sha256').update(body).digest('hex'), file: file.toString('hex') })
}
process.stdout.write(JSON.stringify(out))
