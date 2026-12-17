import fs from 'node:fs/promises'
import path from 'node:path'

const LOCALES_DIR = path.resolve('src/i18n/locales')

function stableStringify(obj) {
  return `${JSON.stringify(obj, null, 2)}\n`
}

// Concurrency-page queue-depth observability: per-scope queued column,
// live queued KPI tile and the window's peak-queued tile.
const newKeys = {
  en: {
    'Peak queued': 'Peak queued',
    'Peak queue depth observed in the selected window.':
      'Peak queue depth observed in the selected window.',
    'Requests currently waiting in the bounded queue.':
      'Requests currently waiting in the bounded queue.',
  },
  zh: {
    'Peak queued': '峰值排队',
    'Peak queue depth observed in the selected window.':
      '所选窗口内观测到的最大排队深度。',
    'Requests currently waiting in the bounded queue.':
      '当前在网关有界队列中等待的请求数。',
  },
  'zh-TW': {
    'Peak queued': '峰值排隊',
    'Peak queue depth observed in the selected window.':
      '所選視窗內觀測到的最大排隊深度。',
    'Requests currently waiting in the bounded queue.':
      '目前在閘道有界佇列中等待的請求數。',
  },
  fr: {
    'Peak queued': "File d'attente max",
    'Peak queue depth observed in the selected window.':
      'Profondeur de file maximale observée sur la période sélectionnée.',
    'Requests currently waiting in the bounded queue.':
      'Requêtes actuellement en attente dans la file bornée de la passerelle.',
  },
  ja: {
    'Peak queued': '最大待行数',
    'Peak queue depth observed in the selected window.':
      '選択した期間で観測された最大待行数。',
    'Requests currently waiting in the bounded queue.':
      '現在ゲートウェイの有界キューで待機中のリクエスト数。',
  },
  ru: {
    'Peak queued': 'Пик очереди',
    'Peak queue depth observed in the selected window.':
      'Максимальная глубина очереди за выбранный период.',
    'Requests currently waiting in the bounded queue.':
      'Запросы, ожидающие в ограниченной очереди шлюза.',
  },
  vi: {
    'Peak queued': 'Đỉnh hàng đợi',
    'Peak queue depth observed in the selected window.':
      'Độ sâu hàng đợi lớn nhất trong khoảng đã chọn.',
    'Requests currently waiting in the bounded queue.':
      'Các yêu cầu hiện đang chờ trong hàng đợi có giới hạn của gateway.',
  },
}

async function main() {
  let totalAdded = 0

  for (const [locale, trans] of Object.entries(newKeys)) {
    const filePath = path.join(LOCALES_DIR, `${locale}.json`)
    const json = JSON.parse(await fs.readFile(filePath, 'utf8'))

    let count = 0
    for (const [key, value] of Object.entries(trans)) {
      if (json.translation[key] !== value) {
        json.translation[key] = value
        count++
      }
    }

    // Keep the flat translation object alphabetically sorted like sync does.
    json.translation = Object.fromEntries(
      Object.entries(json.translation).sort(([a], [b]) => {
        if (a === b) return 0
        return a < b ? -1 : 1
      })
    )

    if (count > 0) {
      await fs.writeFile(filePath, stableStringify(json), 'utf8')
      totalAdded += count
      console.log(`${locale}: ${count} change(s) written`)
    } else {
      console.log(`${locale}: up to date`)
    }
  }

  console.log(`done: ${totalAdded} write(s)`)
}

main().catch((err) => {
  console.error(err)
  process.exit(1)
})
