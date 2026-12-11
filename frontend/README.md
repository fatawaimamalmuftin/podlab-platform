# PodLab Frontend

React + TypeScript + Vite frontend for the PodLab local proof of concept.

The application includes authentication, dashboard, wallet and transaction history, mock payment intents, FakeRuntime container management, and a mock AI marketplace. All API access is handled through the typed client in `src/api.ts`.

## Run locally

From this directory:

```bash
npm install
npm run dev
```

Vite binds to `127.0.0.1:5173`. The backend must be running at the configured local API origin. See the root [README](../README.md) for the full database and backend setup.

## Quality checks

```bash
npm test
npx tsc -b --pretty false
npm run lint
npm run build
npm audit --audit-level=low
```

The payment and AI screens use local mock providers. The container screen uses FakeRuntime; it does not run Docker containers or user workloads.
