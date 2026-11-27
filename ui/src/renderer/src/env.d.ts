/// <reference types="vite/client" />

import type { OctHostApi } from '../../preload'

declare global {
  interface Window {
    octHost: OctHostApi
  }
}

export {}
