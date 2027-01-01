import { Component, Input } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap } from '@angular/router';
import { BehaviorSubject, Subject } from 'rxjs';
import { ShareViewComponent } from './share-view.component';
import { AuthService } from '../../../core/services/auth.service';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { EntryListComponent } from '../../entries/entry-list/entry-list.component';
import { EntryDetailModalComponent } from '../../entries/entry-detail-modal/entry-detail-modal.component';
import { EntryMapModalComponent } from '../../entries/entry-map-modal/entry-map-modal.component';
import { FullscreenSettingsModalComponent } from '../../entries/fullscreen-settings-modal/fullscreen-settings-modal.component';

@Component({ selector: 'app-entry-list', standalone: true, template: '<div class="stub-list"></div>' })
class StubEntryListComponent {
  @Input() shareMode = false;
}

@Component({ selector: 'app-entry-detail-modal', standalone: true, template: '' })
class StubEntryDetailModalComponent {}

@Component({ selector: 'app-entry-map-modal', standalone: true, template: '' })
class StubEntryMapModalComponent {}

@Component({ selector: 'app-fullscreen-settings-modal', standalone: true, template: '' })
class StubFullscreenSettingsModalComponent {}

describe('ShareViewComponent', () => {
  let fixture: ComponentFixture<ShareViewComponent>;
  let component: ShareViewComponent;
  let paramMap$: BehaviorSubject<ReturnType<typeof convertToParamMap>>;
  let fragment$: BehaviorSubject<string | null>;
  let shareAuthError$: Subject<number>;
  let authSpy: jasmine.SpyObj<AuthService>;
  let modalSpy: jasmine.SpyObj<ModalService>;
  let notificationSpy: jasmine.SpyObj<NotificationService>;

  const validToken = 'shr_' + 'a'.repeat(64);

  beforeEach(async () => {
    paramMap$ = new BehaviorSubject(convertToParamMap({ id: 'db1' }));
    fragment$ = new BehaviorSubject<string | null>(`token=${validToken}`);
    shareAuthError$ = new Subject<number>();

    authSpy = jasmine.createSpyObj<AuthService>(
      'AuthService',
      ['setShareToken'],
      { shareAuthError$: shareAuthError$.asObservable() },
    );
    modalSpy = jasmine.createSpyObj<ModalService>('ModalService', ['close']);
    notificationSpy = jasmine.createSpyObj<NotificationService>('NotificationService', [
      'clearGlobalError',
    ]);

    await TestBed.configureTestingModule({
      imports: [ShareViewComponent],
      providers: [
        {
          provide: ActivatedRoute,
          useValue: {
            paramMap: paramMap$.asObservable(),
            fragment: fragment$.asObservable(),
          },
        },
        { provide: AuthService, useValue: authSpy },
        { provide: ModalService, useValue: modalSpy },
        { provide: NotificationService, useValue: notificationSpy },
      ],
    })
      .overrideComponent(ShareViewComponent, {
        remove: {
          imports: [
            EntryListComponent,
            EntryDetailModalComponent,
            EntryMapModalComponent,
            FullscreenSettingsModalComponent,
          ],
        },
        add: {
          imports: [
            StubEntryListComponent,
            StubEntryDetailModalComponent,
            StubEntryMapModalComponent,
            StubFullscreenSettingsModalComponent,
          ],
        },
      })
      .compileComponents();

    fixture = TestBed.createComponent(ShareViewComponent);
    component = fixture.componentInstance;
  });

  it('sets the in-memory share token and mounts entry list in share mode', () => {
    fixture.detectChanges();

    expect(authSpy.setShareToken).toHaveBeenCalledWith(validToken);
    expect(component.viewState().status).toBe('ready');
    expect(fixture.nativeElement.querySelector('.stub-list')).not.toBeNull();
  });

  it('shows unavailable card without a sign-in link when fragment token is invalid', () => {
    fragment$.next('token=not-a-valid-token');
    fixture.detectChanges();

    expect(authSpy.setShareToken).toHaveBeenCalledWith(null);
    expect(component.viewState().status).toBe('unavailable');
    const text = fixture.nativeElement.textContent as string;
    expect(text).toContain('Share Link Unavailable');
    expect(text.toLowerCase()).not.toContain('sign in');
  });

  it('clears token, closes modals, and clears global error on shareAuthError$', () => {
    fixture.detectChanges();
    shareAuthError$.next(401);
    fixture.detectChanges();

    expect(component.viewState().status).toBe('unavailable');
    expect(authSpy.setShareToken).toHaveBeenCalledWith(null);
    expect(modalSpy.close).toHaveBeenCalledWith(EntryDetailModalComponent.MODAL_ID);
    expect(modalSpy.close).toHaveBeenCalledWith(EntryMapModalComponent.MODAL_ID);
    expect(modalSpy.close).toHaveBeenCalledWith(FullscreenSettingsModalComponent.MODAL_ID);
    expect(notificationSpy.clearGlobalError).toHaveBeenCalled();
  });

  it('clears the in-memory share token on destroy', () => {
    fixture.detectChanges();
    authSpy.setShareToken.calls.reset();

    fixture.destroy();
    expect(authSpy.setShareToken).toHaveBeenCalledWith(null);
  });

  it('increments sessionKey and closes modals when the fragment token changes on the same database', () => {
    fixture.detectChanges();
    const firstState = component.viewState();
    expect(firstState.status).toBe('ready');
    const firstKey = firstState.status === 'ready' ? firstState.sessionKey : -1;

    modalSpy.close.calls.reset();
    const secondToken = 'shr_' + 'b'.repeat(64);
    fragment$.next(`token=${secondToken}`);
    fixture.detectChanges();

    const secondState = component.viewState();
    expect(secondState.status).toBe('ready');
    expect(secondState.status === 'ready' ? secondState.sessionKey : -1).toBeGreaterThan(firstKey);
    expect(authSpy.setShareToken).toHaveBeenCalledWith(secondToken);
    expect(modalSpy.close).toHaveBeenCalledWith(EntryDetailModalComponent.MODAL_ID);
  });
});
