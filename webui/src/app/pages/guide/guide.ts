import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Session } from '../../core/session';
import { CodeBox } from '../../ui/code-box';
import { Icon, IconName } from '../../ui/icon';
import { Logo } from '../../ui/logo';
import { ThemeToggle } from '../../ui/theme-toggle';

interface Step {
  text: string;
  code?: string;
}

interface Platform {
  id: string;
  label: string;
  install: Step[];
  logs: Step[];
}

const REPO = 'https://raw.githubusercontent.com/DenocyteLab/CrossCopyPaste/master';

const PLATFORMS: Platform[] = [
  {
    id: 'unraid',
    label: 'Unraid',
    install: [
      {
        text: 'In the Unraid terminal, add the template:',
        code: `wget -qO /boot/config/plugins/dockerMan/templates-user/my-CrossCopyPaste.xml \\\n  ${REPO}/unraid/crosscopypaste.xml`,
      },
      { text: 'Go to Docker › Add Container and pick the CrossCopyPaste template.' },
      { text: 'Keep the port (8443) and the appdata folder as they are, then click Apply.' },
    ],
    logs: [{ text: 'Go to the Docker tab.' }, { text: 'Click the CrossCopyPaste icon and choose Logs.' }],
  },
  {
    id: 'compose',
    label: 'Docker Compose',
    install: [
      {
        text: 'Make a folder and download the compose file:',
        code: `mkdir crosscopypaste && cd crosscopypaste\ncurl -fsSLO ${REPO}/docker-compose.yml`,
      },
      { text: 'Start it:', code: 'docker compose up -d' },
    ],
    logs: [{ text: 'In the same folder, run:', code: 'docker compose logs crosscopypaste' }],
  },
  {
    id: 'docker',
    label: 'Docker',
    install: [
      {
        text: 'Run:',
        code:
          'docker run -d --name crosscopypaste --restart unless-stopped \\\n' +
          '  -p 8443:8443 -e PUID=1000 -e PGID=1000 \\\n' +
          '  -v "$PWD/crosscopypaste":/data \\\n' +
          '  --read-only --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID \\\n' +
          '  --security-opt no-new-privileges --ulimit core=0 \\\n' +
          '  ghcr.io/denocytelab/crosscopypaste:latest',
      },
    ],
    logs: [{ text: 'Run:', code: 'docker logs crosscopypaste' }],
  },
  {
    id: 'synology',
    label: 'Synology',
    install: [
      { text: 'Open Container Manager › Project › Create.' },
      { text: 'Name it crosscopypaste, choose a folder, and paste in docker-compose.yml from the repository.' },
      { text: 'Click Next, then Done. The container starts on its own.' },
    ],
    logs: [{ text: 'In Container Manager › Container, select crosscopypaste and open Details › Log.' }],
  },
  {
    id: 'portainer',
    label: 'Portainer',
    install: [
      { text: 'Go to Stacks › Add stack and name it crosscopypaste.' },
      { text: 'Paste docker-compose.yml from the repository into the web editor.' },
      { text: 'Click Deploy the stack.' },
    ],
    logs: [{ text: 'Go to Containers, open crosscopypaste and click Logs.' }],
  },
];

const DEVICES: { name: string; icon: IconName; text: string }[] = [
  { name: 'Android', icon: 'android', text: 'Scan the QR code with the Camera app, then tap Open Cross Copy Paste.' },
  { name: 'iPhone', icon: 'iphone', text: 'Same as Android: scan with the Camera app and open the Cross Copy Paste app.' },
  { name: 'Windows', icon: 'desktop', text: 'Open Settings from the tray icon, paste the setup code and click Save.' },
  { name: 'Linux and Mac terminal', icon: 'terminal', text: 'Run ccopy setup and paste the setup code.' },
];

@Component({
  selector: 'ccopy-guide',
  imports: [CodeBox, Icon, Logo, ThemeToggle, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './guide.css',
  templateUrl: './guide.html',
})
export class Guide {
  protected readonly session = inject(Session);

  protected readonly platforms = PLATFORMS;
  protected readonly devices = DEVICES;
  protected readonly selected = signal(PLATFORMS[0].id);
  protected readonly platform = computed(() => PLATFORMS.find((p) => p.id === this.selected()) ?? PLATFORMS[0]);
  protected readonly setUp = computed(() => this.session.status()?.setUp ?? false);

  constructor() {
    void this.session.ready();
  }
}
