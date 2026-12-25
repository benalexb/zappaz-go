'use client'

import { Trans, useTranslation } from 'react-i18next'
import {
  Pagination,
  PaginationContent,
  PaginationItem,
  PaginationLink,
  PaginationNext,
  PaginationPrevious,
} from '@/components/ui/pagination'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

interface TablePaginationProps {
  page: number
  pageSize: number
  totalPages: number
  total: number
  onPageChange: (page: number) => void
  onPageSizeChange: (pageSize: number) => void
}

function PageSizeSelect({ value, onChange }: { value: number; onChange: (value: string) => void }) {
  const { t } = useTranslation('common')
  return (
    <Select value={String(value)} onValueChange={onChange}>
      <SelectTrigger className="w-20" aria-label={t('pagination.pageSize')}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {[25, 50, 100].map((size) => (
          <SelectItem key={size} value={String(size)}>
            {size}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

export function TablePagination({
  page,
  pageSize,
  totalPages,
  total,
  onPageChange,
  onPageSizeChange,
}: TablePaginationProps) {
  const { t } = useTranslation('common')
  const handleSelectPageSize = (val: string) => {
    onPageSizeChange(Number(val))
    onPageChange(1)
  }

  return (
    <Pagination className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex items-center gap-2">
        <Trans
          t={t}
          i18nKey="pagination.summary"
          values={{ total }}
          components={{
            label: <p className="hidden sm:flex text-sm text-muted-foreground" />,
            size: <PageSizeSelect value={pageSize} onChange={handleSelectPageSize} />,
            total: <p className="text-sm text-muted-foreground" />,
          }}
        />
      </div>
      <PaginationContent>
        {page > 1 && (
          <PaginationItem className="hidden sm:flex cursor-pointer">
            <PaginationPrevious onClick={() => onPageChange(page - 1)} />
          </PaginationItem>
        )}

        {/* First Page */}
        <PaginationItem>
          <PaginationLink isActive={page === 1} onClick={() => onPageChange(1)}>
            {1}
          </PaginationLink>
        </PaginationItem>

        {/* Previous page (if not 1 or 2) */}
        {page > 2 && (
          <PaginationItem>
            <PaginationLink onClick={() => onPageChange(page - 1)}>{page - 1}</PaginationLink>
          </PaginationItem>
        )}

        {/* Current page (if not 1 or last) */}
        {page !== 1 && page !== totalPages && totalPages > 0 && (
          <PaginationItem>
            <PaginationLink isActive onClick={() => onPageChange(page)}>
              {page}
            </PaginationLink>
          </PaginationItem>
        )}

        {/* Next page (if not last or second to last) */}
        {page < totalPages - 1 && (
          <PaginationItem>
            <PaginationLink onClick={() => onPageChange(page + 1)}>{page + 1}</PaginationLink>
          </PaginationItem>
        )}

        {/* ... and last page */}
        {page < totalPages - 2 && (
          <PaginationItem>
            <span className="px-2 text-muted-foreground">{'...'}</span>
          </PaginationItem>
        )}

        {/* Last page (if not 1) */}
        {totalPages > 1 && (
          <PaginationItem>
            <PaginationLink isActive={page === totalPages} onClick={() => onPageChange(totalPages)}>
              {totalPages}
            </PaginationLink>
          </PaginationItem>
        )}

        {page < totalPages && (
          <PaginationItem className="hidden sm:flex cursor-pointer">
            <PaginationNext onClick={() => onPageChange(page + 1)} />
          </PaginationItem>
        )}
      </PaginationContent>
    </Pagination>
  )
}
