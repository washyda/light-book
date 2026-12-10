import lightBookIcon from './assets/lightbook.svg?inline'

export function LightBookMark({ size = 32 }: { size?: number }) {
  return <img src={lightBookIcon} alt="" aria-hidden="true" width={size} height={size} className="block shrink-0" />
}
