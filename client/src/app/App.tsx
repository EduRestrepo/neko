import { lazy, Suspense } from 'react'
import { useStore } from 'zustand'
import { IconContext } from '@phosphor-icons/react'
import { useShallow } from 'zustand/react/shallow'
import { useTranslation } from 'react-i18next'
import { useNeko } from '@/state/provider'
import { useSlot } from '@/plugins'
import { WebRTCTransport } from '@m1k1o/neko'
import { cn } from '@/lib/utils'
import logo from '@/assets/images/logo.svg'
import { Dialog } from '@/components/Dialog'
import { Toaster } from '@/components/ui/sonner'
import { Header } from '@/layout/Header'
import { RoomBar } from '@/layout/RoomBar'
import { Stage } from '@/features/video/Stage'
import { MemberMenu } from '@/features/members/MemberMenu'
import { Connect } from '@/features/connect/Connect'
import { ErrorBoundary } from './ErrorBoundary'

const Side = lazy(() => import('@/layout/Side').then((m) => ({ default: m.Side })))
const About = lazy(() => import('@/features/about/About').then((m) => ({ default: m.About })))

const params = new URL(location.href).searchParams
const cast = !!params.get('cast')
const videoOnly = cast || !!params.get('embed')

export function App() {
  const { t } = useTranslation()
  const { client, app } = useNeko()
  const connected = useStore(client.store, (s) => s.connection.status === 'connected')
  const { side, about } = useStore(
    app,
    useShallow((s) => ({ side: s.side, about: s.about })),
  )
  const memberMenu = useSlot('member.menu')

  if (!WebRTCTransport.supported()) {
    return (
      <div className="absolute inset-0 flex items-center justify-center">
        <div className="w-[320px] rounded-[5px] bg-background-secondary p-2.5">
          <div className="flex w-full items-center justify-center">
            <img src={logo} alt="n.eko" className="mr-2.5 h-[90px]" />
            <span className="text-[30px] leading-14">
              <b className="font-black">n</b>.eko
            </span>
          </div>
          <div className="flex flex-col">
            <span className="block text-center leading-7.5 uppercase">{t('unsupported')}</span>
          </div>
        </div>
      </div>
    )
  }

  const expanded = !videoOnly && side
  return (
    // every icon filled, as in the v2 client (phosphor defaults to the outline `regular` weight)
    <IconContext.Provider value={{ weight: 'fill' }}>
      <div
        id="neko"
        className="tablet:relative tablet:max-h-none tablet:flex-col absolute inset-0 flex max-h-[100vh] max-w-[100vw]"
      >
        <main
          className={cn(
            'flex min-w-[360px] max-w-full grow flex-col overflow-auto',
            expanded ? 'tablet:portrait:h-[40vh] tablet:landscape:h-screen' : 'tablet:h-screen',
          )}
        >
          {!videoOnly && (
            <header className="flex h-menu shrink-0 bg-background-tertiary" data-testid="header">
              <Header />
            </header>
          )}
          {/* .video-container: index.html sizes it before the app renders (iOS) */}
          <div className="video-container flex max-w-full grow bg-black/40">
            <Stage hideControls={cast} extraControls={videoOnly} />
          </div>
          {!videoOnly && <RoomBar />}
        </main>
        {!videoOnly && <MemberMenu items={memberMenu} />}
        {expanded && (
          <ErrorBoundary>
            <Suspense fallback={null}>
              <Side />
            </Suspense>
          </ErrorBoundary>
        )}
        {!connected && <Connect />}
        {!videoOnly && <Toaster />}
        {about && (
          <Suspense fallback={null}>
            <About />
          </Suspense>
        )}
        <Dialog />
      </div>
    </IconContext.Provider>
  )
}
