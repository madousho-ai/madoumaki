// 文档站（docs/.vitepress）也从这里取这两个地址，改的时候两边一起生效
export const PROJECT_URL = 'https://github.com/madousho-ai/madoumaki'
export const DOCS_URL = 'https://madoumaki-docs.madousho.ai'

// 和 docs/scripts/build-all.sh 的版本路径一致：正式版 vX.Y.Z 的文档在 /vX.Y/，其他构建对应 master 的 /dev/
export function docsURL(tag: string): string {
  const m = /^(v\d+\.\d+)\.\d+$/.exec(tag)
  return `${DOCS_URL}/${m ? m[1] : 'dev'}/`
}
