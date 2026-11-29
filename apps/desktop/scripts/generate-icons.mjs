import { Buffer } from "node:buffer";
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";
import { deflateSync } from "node:zlib";

const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) {
      c = (c & 1) !== 0 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    }
    table[n] = c >>> 0;
  }
  return table;
})();

function crc32(buf) {
  let crc = 0xffffffff;
  for (let i = 0; i < buf.length; i++) {
    crc = (CRC_TABLE[(crc ^ buf[i]) & 0xff] ^ (crc >>> 8)) >>> 0;
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function makeChunk(type, data) {
  const typeBytes = Buffer.from(type, "ascii");
  const lengthBuf = Buffer.alloc(4);
  lengthBuf.writeUInt32BE(data.length, 0);

  const crcInput = Buffer.concat([typeBytes, data]);
  const crcBuf = Buffer.alloc(4);
  crcBuf.writeUInt32BE(crc32(crcInput), 0);

  return Buffer.concat([lengthBuf, typeBytes, data, crcBuf]);
}

function encodePngRgba(width, height, rgba) {
  const signature = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]);

  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // 8-bit depth
  ihdr[9] = 6; // RGBA
  ihdr[10] = 0; // deflate compression
  ihdr[11] = 0; // adaptive filter
  ihdr[12] = 0; // non-interlaced

  const stride = width * 4;
  const rawScanlines = Buffer.alloc((stride + 1) * height);
  for (let y = 0; y < height; y++) {
    const rowOffset = y * (stride + 1);
    rawScanlines[rowOffset] = 0; // filter type None
    rgba.copy(rawScanlines, rowOffset + 1, y * stride, (y + 1) * stride);
  }

  const compressed = deflateSync(rawScanlines, { level: 9 });
  return Buffer.concat([
    signature,
    makeChunk("IHDR", ihdr),
    makeChunk("IDAT", compressed),
    makeChunk("IEND", Buffer.alloc(0)),
  ]);
}

function clamp01(v) {
  return v < 0 ? 0 : v > 1 ? 1 : v;
}

function sdRoundedBox(px, py, cx, cy, halfW, halfH, radius) {
  const dx = Math.abs(px - cx) - (halfW - radius);
  const dy = Math.abs(py - cy) - (halfH - radius);
  const outsideX = Math.max(dx, 0);
  const outsideY = Math.max(dy, 0);
  const outside = Math.hypot(outsideX, outsideY);
  const inside = Math.min(Math.max(dx, dy), 0);
  return outside + inside - radius;
}

function sdCapsule(px, py, ax, ay, bx, by, radius) {
  const pax = px - ax;
  const pay = py - ay;
  const bax = bx - ax;
  const bay = by - ay;
  const denom = bax * bax + bay * bay;
  const h = denom > 0 ? clamp01((pax * bax + pay * bay) / denom) : 0;
  return Math.hypot(pax - bax * h, pay - bay * h) - radius;
}

function blendPixel(buf, idx, r, g, b, alpha) {
  const srcA = clamp01(alpha);
  if (srcA <= 0) return;
  const dstA = buf[idx + 3] / 255;
  const outA = srcA + dstA * (1 - srcA);
  if (outA <= 0) return;

  buf[idx] = Math.round((r * srcA + buf[idx] * dstA * (1 - srcA)) / outA);
  buf[idx + 1] = Math.round((g * srcA + buf[idx + 1] * dstA * (1 - srcA)) / outA);
  buf[idx + 2] = Math.round((b * srcA + buf[idx + 2] * dstA * (1 - srcA)) / outA);
  buf[idx + 3] = Math.round(outA * 255);
}

function buildAppIconPng(size = 512) {
  const rgba = Buffer.alloc(size * size * 4);
  const center = (size - 1) / 2;
  const halfCard = size * 0.42;
  const cornerRadius = size * 0.195;

  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const idx = (y * size + x) * 4;
      const distCard = sdRoundedBox(x, y, center, center, halfCard, halfCard, cornerRadius);
      const cardAlpha = clamp01(0.5 - distCard);

      if (cardAlpha > 0) {
        const t = (x + y) / (2 * size);
        const bgR = Math.round(20 + 18 * t);
        const bgG = Math.round(22 + 20 * t);
        const bgB = Math.round(32 + 38 * t);
        blendPixel(rgba, idx, bgR, bgG, bgB, cardAlpha);

        // Subtle inner highlight border
        const borderAlpha = clamp01(1 - Math.abs(distCard + 1.5)) * 0.18 * cardAlpha;
        blendPixel(rgba, idx, 255, 255, 255, borderAlpha);
      }

      // Stylized Baton relay bars (two offset capsules + handoff node)
      const barRadius = size * 0.046;
      const dTopBar = sdCapsule(
        x,
        y,
        size * 0.30,
        size * 0.37,
        size * 0.58,
        size * 0.37,
        barRadius,
      );
      const dBottomBar = sdCapsule(
        x,
        y,
        size * 0.42,
        size * 0.63,
        size * 0.70,
        size * 0.63,
        barRadius,
      );
      const dConnector = sdCapsule(
        x,
        y,
        size * 0.55,
        size * 0.37,
        size * 0.45,
        size * 0.63,
        size * 0.032,
      );

      const connectorAlpha = clamp01(0.5 - dConnector) * cardAlpha;
      if (connectorAlpha > 0) {
        blendPixel(rgba, idx, 99, 102, 241, connectorAlpha * 0.95);
      }

      const barsDist = Math.min(dTopBar, dBottomBar);
      const barsAlpha = clamp01(0.5 - barsDist) * cardAlpha;
      if (barsAlpha > 0) {
        blendPixel(rgba, idx, 248, 250, 252, barsAlpha);
      }
    }
  }

  return encodePngRgba(size, size, rgba);
}

function buildTrayTemplatePng(size = 32) {
  const rgba = Buffer.alloc(size * size * 4);

  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const idx = (y * size + x) * 4;
      const dTopBar = sdCapsule(x, y, size * 0.18, size * 0.32, size * 0.62, size * 0.32, size * 0.085);
      const dBottomBar = sdCapsule(x, y, size * 0.38, size * 0.68, size * 0.82, size * 0.68, size * 0.085);
      const dConnector = sdCapsule(x, y, size * 0.56, size * 0.32, size * 0.44, size * 0.68, size * 0.065);

      const dist = Math.min(dTopBar, dBottomBar, dConnector);
      const alpha = clamp01(0.5 - dist);
      if (alpha > 0) {
        // Pure black + alpha channel for macOS template image and dark/light tray rendering
        blendPixel(rgba, idx, 0, 0, 0, alpha);
      }
    }
  }

  return encodePngRgba(size, size, rgba);
}

export function generateDesktopIcons(resourcesDir) {
  mkdirSync(resourcesDir, { recursive: true });
  writeFileSync(join(resourcesDir, "icon.png"), buildAppIconPng(512));
  writeFileSync(join(resourcesDir, "trayTemplate.png"), buildTrayTemplatePng(32));
}

const currentFile = fileURLToPath(import.meta.url);
if (process.argv[1] && resolve(process.argv[1]) === currentFile) {
  const resourcesDir = resolve(dirname(currentFile), "..", "resources");
  generateDesktopIcons(resourcesDir);
}
