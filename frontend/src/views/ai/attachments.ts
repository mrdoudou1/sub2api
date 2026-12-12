import { hash, type Attachment } from './chat'

export const accepted = 'image/png,image/jpeg,image/webp,.pdf,.docx,.xlsx,.xls,.csv,.tsv,.txt,.md,.json,.xml,.yaml,.yml,.toml,.log,.py,.go,.js,.ts,.tsx,.jsx,.vue,.html,.css,.java,.c,.cpp,.h,.rs,.sh,.sql,.php,.rb,.swift,.kt,.cs,.ini'

async function documentText(data: ArrayBuffer, ext: string) {
  if (ext === 'pdf') {
    const pdf = await import('pdfjs-dist')
    pdf.GlobalWorkerOptions.workerSrc = (await import('pdfjs-dist/build/pdf.worker.min.mjs?url')).default
    const task = pdf.getDocument({ data, isEvalSupported: false, useWorkerFetch: false, useSystemFonts: true })
    try {
      const doc = await task.promise
      if (doc.numPages > 150) throw Error('PDF 最多支持 150 页')
      const pages: string[] = []
      for (let i = 1; i <= doc.numPages; i++) {
        const page = await doc.getPage(i)
        const text = await page.getTextContent()
        pages.push(text.items.map(item => 'str' in item ? item.str + (item.hasEOL ? '\n' : '') : '').join(' '))
        page.cleanup()
      }
      return pages.join('\n')
    } finally { await task.destroy() }
  }
  if (ext === 'docx' || ext === 'xlsx') {
    const { unzipSync, strFromU8 } = await import('fflate')
    let bytes = 0
    const zip = unzipSync(new Uint8Array(data), { filter: f => {
      bytes += f.originalSize
      if (bytes > 32 * 1024 * 1024) throw Error('解压后的文件过大')
      return f.name === 'word/document.xml'
    } })
    if (ext === 'docx') {
      if (!zip['word/document.xml']) throw Error('无法读取 Word 文档')
      const xml = new DOMParser().parseFromString(strFromU8(zip['word/document.xml']), 'application/xml')
      return Array.from(xml.getElementsByTagNameNS('*','p'), p => p.textContent).join('\n')
    }
  }
  if (ext === 'xls' || ext === 'xlsx') {
    const xlsx = await import('xlsx')
    const book = xlsx.read(data, { type: 'array', sheetRows: 5001 })
    return book.SheetNames.map(name => {
      const sheet = book.Sheets[name]
      const range = xlsx.utils.decode_range(sheet['!ref'] || 'A1')
      if (sheet['!fullref'] || range.e.r >= 5000 || range.e.c > 255) throw Error('每个工作表最多 5000 行、256 列')
      return name + '\n' + xlsx.utils.sheet_to_csv(sheet)
    }).join('\n')
  }
  const text = new TextDecoder('utf-8', {fatal:true}).decode(data)
  if (text.includes('\0')) throw Error('文件不是 UTF-8 文本')
  return text
}

export async function parseFile(file: File, known: Attachment[]): Promise<Attachment> {
  if (file.size > 10 * 1024 * 1024 || !file.size) throw Error('单个文件应非空且不超过 10 MB')
  const data = await file.arrayBuffer()
  const id = await hash(data)
  const existing = known.find(f => f.hash === id)
  if (existing) return existing
  const item: Attachment = { name: file.name, hash: id }
  if (/^image\/(png|jpeg|webp)$/.test(file.type)) {
    const bitmap = await createImageBitmap(file)
    bitmap.close()
    item.image = await new Promise<string>((resolve,reject) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result))
      reader.onerror = () => reject(Error('图片读取失败'))
      reader.readAsDataURL(file)
    })
  } else {
    const ext = file.name.split('.').pop()!.toLowerCase()
    if (!accepted.split(',').includes('.' + ext)) throw Error('不支持该文件格式')
    item.text = (await documentText(data,ext)).trim()
    if (!item.text) throw Error('未提取到文字，请将扫描件转为图片')
    if (item.text.length > 300000) throw Error('提取文字超过 30 万字符，请拆分文件')
  }
  return item
}
