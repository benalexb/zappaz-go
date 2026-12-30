import '../support/pt-br'
import { createRoot } from 'react-dom/client'
import PdfDocument from '../../src/components/chat/pdf-document.tsx'
import { MergedReportsObserver } from '../support/merged-reports.ts'

window.IntersectionObserver = MergedReportsObserver
const container = document.getElementById('root')
if (!container) throw Error('Missing root')
const pdf = new Blob([
  `%PDF-1.4
1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj
2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj
3 0 obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >> endobj
4 0 obj << /Length 40 >> stream
BT /F1 20 Tf 20 100 Td (Order 4711) Tj ET
endstream endobj
5 0 obj << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> endobj
trailer << /Root 1 0 R >>
%%EOF`,
])
createRoot(container).render(<PdfDocument blob={pdf} />)
