import { BookOpen } from 'lucide-react'
import { memo } from 'react'
import './bookCover.css'

function coverDesign(title: string) {
  let hash = 0
  for (const letter of title) hash = (Math.imul(31, hash) + (letter.codePointAt(0) ?? 0)) | 0
  return (hash >>> 0) % 6
}

export const BookCover = memo(function BookCover({ title, author, className = '' }: {
  title: string; author?: string; className?: string
}) {
  return <span className={'book-cover ' + className} data-cover-design={coverDesign(title)} aria-hidden="true">
    <span className="book-cover-binding" />
    <span className="book-cover-type">
      <BookOpen className="book-cover-icon" strokeWidth={1.6} />
      <span className="book-cover-title">{title}</span>
      {author && <span className="book-cover-author">{author}</span>}
    </span>
  </span>
})
