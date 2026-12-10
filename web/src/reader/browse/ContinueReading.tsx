import { ChevronRight } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { memo, useId } from 'react'
import type { ShelfBook } from '../models'
import { BookCover } from './BookCover'
import './continueReading.css'

export const ContinueReading = memo(function ContinueReading({ book, open, onIntent }: {
  book: ShelfBook; open: (book: ShelfBook) => void; onIntent?: () => void
}) {
  const heading = useId()
  return <section className="continue-reading" aria-labelledby={heading}>
    <h2 className="shelf-section-title" id={heading}>继续阅读</h2>
    <Button variant="ghost" className="continue-reading-link" onPress={() => open(book)} onHoverStart={onIntent} onFocus={onIntent} aria-label={'继续阅读 ' + book.title}>
      <BookCover title={book.title} author={book.author} />
      <span className="continue-reading-copy">
        <strong>{book.title}</strong>
        <small>读至第 {book.progress.chapter + 1} 章 · 共 {book.chapters} 章</small>
      </span>
      <ChevronRight aria-hidden="true" />
    </Button>
  </section>
})
