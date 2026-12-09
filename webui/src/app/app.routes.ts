import { inject } from '@angular/core';
import { CanActivateFn, CanMatchFn, RedirectCommand, Router, Routes } from '@angular/router';
import { lazy } from './core/lazy';
import { Session } from './core/session';
import { CloudLogin } from './pages/cloud/cloud-login';
import { CloudReset } from './pages/cloud/cloud-reset';
import { CloudSignup } from './pages/cloud/cloud-signup';
import { Dashboard } from './pages/dashboard/dashboard';
import { Guide } from './pages/guide/guide';
import { Join } from './pages/join/join';
import { Login } from './pages/login/login';
import { Offline } from './pages/offline/offline';
import { Setup } from './pages/setup/setup';

/**
 * Every other route needs the server's status. Without it nothing is guessed:
 * "Can't connect" shows, and the address bar keeps the page that was wanted.
 */
const reachable: CanMatchFn = async () => {
  const router = inject(Router);
  if (await inject(Session).ready()) return true;
  return new RedirectCommand(router.parseUrl('/offline'), { skipLocationChange: true });
};

/** Routes for Cross Copy Paste Cloud only. */
const cloud: CanMatchFn = async () => {
  const session = inject(Session);
  await session.ready();
  return session.cloud;
};

/** Routes for a self-hosted server only. */
const selfHosted: CanMatchFn = async () => {
  const session = inject(Session);
  await session.ready();
  return !session.cloud;
};

/** The dashboard and account: need the server set up and this browser signed in. */
const signedIn: CanActivateFn = async () => {
  const session = inject(Session);
  const router = inject(Router);
  await session.ready();
  if (!session.setUp) return router.parseUrl('/setup');
  if (session.suspended) return router.parseUrl('/suspended');
  return session.signedIn || router.parseUrl('/login');
};

/** Cloud: only while signed in to a suspended account. */
const suspended: CanActivateFn = async () => {
  const session = inject(Session);
  const router = inject(Router);
  await session.ready();
  return session.suspended || router.parseUrl(session.signedIn ? session.home : '/login');
};

const signedOut: CanActivateFn = async () => {
  const session = inject(Session);
  const router = inject(Router);
  await session.ready();
  if (!session.setUp) return router.parseUrl('/setup');
  if (session.suspended) return router.parseUrl('/suspended');
  return !session.signedIn || router.parseUrl(session.home);
};

/** After a passkey that can't unlock: only while the password is still wanted. */
const unlocking: CanActivateFn = async () => {
  const session = inject(Session);
  const router = inject(Router);
  await session.ready();
  if (session.suspended) return router.parseUrl('/suspended');
  return !!session.unlockFor || router.parseUrl(session.signedIn ? session.home : '/login');
};

const notSetUp: CanActivateFn = async () => {
  const session = inject(Session);
  const router = inject(Router);
  await session.ready();
  return !session.setUp || router.parseUrl('/login');
};

// The server serves the page at exactly these paths, and (as a 404) at those that don't exist (server/internal/webui/webui.go).
// On the Cloud, "/" is the website, so the dashboard is at /app.
export const routes: Routes = [
  // These two work without the server.
  { path: 'guide', component: Guide, title: 'Setup guide · Cross Copy Paste' },
  { path: 'join', component: Join, title: 'Set up this device · Cross Copy Paste' },
  {
    path: 'offline',
    component: Offline,
    canMatch: [() => inject(Session).offline()],
    title: 'Can’t connect · Cross Copy Paste',
  },
  {
    path: '',
    canMatch: [reachable],
    children: [
      {
        path: '',
        component: Dashboard,
        canMatch: [selfHosted],
        canActivate: [signedIn],
        title: 'Cross Copy Paste',
      },
      { path: '', redirectTo: 'app', pathMatch: 'full' },
      {
        path: 'app',
        component: Dashboard,
        canMatch: [cloud],
        canActivate: [signedIn],
        title: 'Cross Copy Paste',
      },
      {
        path: 'login',
        component: CloudLogin,
        canMatch: [cloud],
        canActivate: [signedOut],
        title: 'Sign in · Cross Copy Paste',
      },
      {
        path: 'login',
        component: Login,
        canActivate: [signedOut],
        title: 'Sign in · Cross Copy Paste',
      },
      {
        path: 'signup',
        component: CloudSignup,
        canMatch: [cloud],
        canActivate: [signedOut],
        title: 'Create your account · Cross Copy Paste',
      },
      {
        path: 'reset',
        component: CloudReset,
        canMatch: [cloud],
        canActivate: [signedOut],
        title: 'Reset your password · Cross Copy Paste',
      },
      {
        path: 'unlock',
        loadComponent: () => lazy(import('./pages/cloud/cloud-unlock')).then((m) => m.CloudUnlock),
        canMatch: [cloud],
        canActivate: [unlocking],
        title: 'Unlock your clips · Cross Copy Paste',
      },
      {
        path: 'account',
        loadComponent: () => lazy(import('./pages/cloud/account')).then((m) => m.Account),
        canMatch: [cloud],
        canActivate: [signedIn],
        title: 'Account · Cross Copy Paste',
      },
      {
        path: 'confirm-email',
        loadComponent: () =>
          lazy(import('./pages/cloud/confirm-email')).then((m) => m.ConfirmEmail),
        canMatch: [cloud],
        title: 'Confirm your new email · Cross Copy Paste',
      },
      {
        path: 'suspended',
        loadComponent: () => lazy(import('./pages/cloud/suspended')).then((m) => m.Suspended),
        canMatch: [cloud],
        canActivate: [suspended],
        title: 'Account suspended · Cross Copy Paste',
      },
      {
        path: 'setup',
        component: Setup,
        canMatch: [selfHosted],
        canActivate: [notSetUp],
        title: 'Set up · Cross Copy Paste',
      },
      {
        path: 'approve',
        loadComponent: () => lazy(import('./pages/approve/approve')).then((m) => m.Approve),
        canMatch: [cloud],
        title: 'Unlock a browser · Cross Copy Paste',
      },
      {
        path: '**',
        loadComponent: () => lazy(import('./pages/not-found/not-found')).then((m) => m.NotFound),
        title: 'Page not found · Cross Copy Paste',
      },
    ],
  },
];
