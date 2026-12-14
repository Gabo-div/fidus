import '@testing-library/jest-dom/vitest'
import { cleanup, configure } from '@testing-library/react'
import { afterEach } from 'vitest'

// The pre-push hook runs these next to the Go tests; under that load a findBy can need more than its default second.
configure({ asyncUtilTimeout: 5000 })

afterEach(cleanup)
