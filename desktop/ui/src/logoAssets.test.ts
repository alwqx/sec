import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const logoSvg = readFileSync(new URL('../../assets/sec-logo.svg', import.meta.url), 'utf8')
const faviconSvg = readFileSync(new URL('../public/favicon.svg', import.meta.url), 'utf8')
const indexHtml = readFileSync(new URL('../index.html', import.meta.url), 'utf8')
const logoPng = readFileSync(new URL('../../assets/sec-logo.png', import.meta.url))
const logoIcns = readFileSync(new URL('../../assets/sec.icns', import.meta.url))

const pngSignature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])

test('Web Favicon 与矢量 Logo 源稿保持一致', () => {
  assert.equal(faviconSvg, logoSvg)
  assert.match(logoSvg, /viewBox="0 0 128 128"/)
})

test('index.html 声明 SVG Favicon 路径', () => {
  assert.match(indexHtml, /<link\s+rel="icon"\s+type="image\/svg\+xml"\s+href="\/favicon\.svg"\s*\/>/)
})

test('sec-logo.png 为 1024x1024 RGBA PNG', () => {
  assert.equal(logoPng.subarray(0, 8).equals(pngSignature), true)
  assert.equal(logoPng.subarray(12, 16).toString('ascii'), 'IHDR')
  assert.equal(logoPng.readUInt32BE(16), 1024)
  assert.equal(logoPng.readUInt32BE(20), 1024)
  assert.equal(logoPng.readUInt8(24), 8)
  assert.equal(logoPng.readUInt8(25), 6) // RGBA
})

test('sec.icns 为合法多尺寸 macOS ICNS 容器', () => {
  assert.equal(logoIcns.subarray(0, 4).toString('ascii'), 'icns')
  assert.equal(logoIcns.readUInt32BE(4), logoIcns.length)

  const frames = new Map<string, number>()
  let offset = 8
  while (offset < logoIcns.length) {
    const type = logoIcns.subarray(offset, offset + 4).toString('ascii')
    const len = logoIcns.readUInt32BE(offset + 4)
    assert.ok(len > 16, `ICNS chunk ${type} length invalid`)
    const payload = logoIcns.subarray(offset + 8, offset + len)
    assert.equal(payload.subarray(0, 8).equals(pngSignature), true, `ICNS chunk ${type} must contain PNG`)
    const width = payload.readUInt32BE(16)
    const height = payload.readUInt32BE(20)
    assert.equal(width, height)
    frames.set(type, width)
    offset += len
  }
  assert.equal(offset, logoIcns.length)

  for (const [type, size] of [
    ['icp4', 16],
    ['icp5', 32],
    ['ic11', 32],
    ['ic12', 64],
    ['ic07', 128],
    ['ic13', 256],
    ['ic08', 256],
    ['ic14', 512],
    ['ic09', 512],
    ['ic10', 1024],
  ] as const) {
    assert.equal(frames.get(type), size)
  }
})
