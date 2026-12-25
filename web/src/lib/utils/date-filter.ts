export function getDateRangeFromFilter(filter: string) {
  const now = new Date()
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate())

  const formatDate = (d: Date, endOfDay = false) => {
    const year = d.getFullYear()
    const month = String(d.getMonth() + 1).padStart(2, '0')
    const day = String(d.getDate()).padStart(2, '0')
    const time = endOfDay ? '23:59:59' : '00:00:00'

    return `${year}-${month}-${day}T${time}`
  }

  switch (filter) {
    case 'today':
      return {
        startDate: formatDate(today),
        endDate: formatDate(now, true),
        granularity: 'day',
      }
    case 'yesterday': {
      const yesterday = new Date(today)
      yesterday.setDate(today.getDate() - 1)
      return {
        startDate: formatDate(yesterday),
        endDate: formatDate(yesterday, true),
        granularity: 'day',
      }
    }
    case 'last-7-days': {
      const d = new Date(today)
      d.setDate(today.getDate() - 7)
      return {
        startDate: formatDate(d),
        endDate: formatDate(now, true),
        granularity: 'day',
      }
    }
    case 'last-30-days': {
      const d = new Date(today)
      d.setDate(today.getDate() - 30)
      return {
        startDate: formatDate(d),
        endDate: formatDate(now, true),
        granularity: 'day',
      }
    }
    case 'current-month': {
      const d = new Date(today.getFullYear(), today.getMonth(), 1)
      return {
        startDate: formatDate(d),
        endDate: formatDate(now, true),
        granularity: 'day',
      }
    }
    case 'last-60-days': {
      const d = new Date(today)
      d.setDate(today.getDate() - 60)
      return {
        startDate: formatDate(d),
        endDate: formatDate(now, true),
        granularity: 'day',
      }
    }
    case 'last-90-days': {
      const d = new Date(today)
      d.setDate(today.getDate() - 90)
      return {
        startDate: formatDate(d),
        endDate: formatDate(now, true),
        granularity: 'week',
      }
    }
    case 'last-180-days': {
      const d = new Date(today)
      d.setDate(today.getDate() - 180)
      return {
        startDate: formatDate(d),
        endDate: formatDate(now, true),
        granularity: 'month',
      }
    }
    case 'current-year': {
      const d = new Date(today.getFullYear(), 0, 1)
      return {
        startDate: formatDate(d),
        endDate: formatDate(now, true),
        granularity: 'month',
      }
    }
    default:
      return {
        granularity: 'day',
      }
  }
}
