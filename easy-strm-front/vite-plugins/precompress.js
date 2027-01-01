import { promises as fs } from 'node:fs'
import path from 'node:path'
import { promisify } from 'node:util'
import zlib from 'node:zlib'

const gzip = promisify(zlib.gzip)
const COMPRESSIBLE = /\.(js|css|html|svg|json)$/
const MIN_BYTES = 1024

/**
 * 构建结束后为静态资源生成 .gz 预压缩文件，配合 nginx `gzip_static on` 直接发送，
 * 省去每次请求的实时压缩。不引入第三方插件。
 */
export function precompress() {
  let outDir = 'dist'
  return {
    name: 'easy-strm-precompress',
    apply: 'build',
    configResolved(config) {
      outDir = path.resolve(config.root, config.build.outDir)
    },
    async closeBundle() {
      const walk = async (dir) => {
        const entries = await fs.readdir(dir, { withFileTypes: true })
        await Promise.all(entries.map(async (entry) => {
          const file = path.join(dir, entry.name)
          if (entry.isDirectory()) return walk(file)
          if (!COMPRESSIBLE.test(entry.name)) return
          const source = await fs.readFile(file)
          if (source.length < MIN_BYTES) return
          const compressed = await gzip(source, { level: 9 })
          if (compressed.length < source.length) await fs.writeFile(`${file}.gz`, compressed)
        }))
      }
      await walk(outDir)
    }
  }
}
