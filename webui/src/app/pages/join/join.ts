import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
} from '@angular/core';
import { DomSanitizer } from '@angular/platform-browser';
import { CLOUD_URL, DeviceCode, appLink, decodeDeviceCode } from '../../core/device-code';
import { duration } from '../../core/format';
import { ticker } from '../../core/poll';
import { Icon } from '../../ui/icon';
import { Logo } from '../../ui/logo';

/**
 * What a phone opens after scanning a device QR code. The setup code is in
 * the link's #fragment, which browsers never send to the server; this page
 * hands it to the app through a ccopy:// link.
 */
@Component({
  selector: 'ccopy-join',
  imports: [Icon, Logo],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './join.css',
  templateUrl: './join.html',
})
export class Join {
  private readonly sanitizer = inject(DomSanitizer);
  private readonly now = signal(Date.now());

  private readonly raw = location.hash.slice(1);
  // A code for anywhere else wasn't made here: this page doesn't pass it on.
  protected readonly code: DeviceCode | null = own(decodeDeviceCode(this.raw));
  protected readonly host = this.code ? new URL(this.code.url).host : '';
  protected readonly expired = computed(() => !!this.code && this.now() >= this.code.expires);
  protected readonly left = computed(() =>
    this.code ? duration(this.code.expires - this.now()) : '',
  );
  // A ccopy: link isn't one Angular lets through on its own; the code was checked by decodeDeviceCode.
  // None for a Cloud code on an iPhone, iPad or Mac: there the Cloud's own link
  // opens the app (Universal Links), and another app could take ccopy:// links.
  protected readonly openLink =
    this.code && !(this.code.url === CLOUD_URL && /\b(iPhone|iPad|Macintosh)\b/.test(navigator.userAgent))
      ? this.sanitizer.bypassSecurityTrustUrl(appLink(this.raw))
      : null;

  constructor() {
    // Keep the code out of the browser's history.
    history.replaceState(history.state, '', '/join');
    ticker(1000, inject(DestroyRef), (t) => this.now.set(t));
  }
}

function own(code: DeviceCode | null): DeviceCode | null {
  return code?.url === location.origin ? code : null;
}
