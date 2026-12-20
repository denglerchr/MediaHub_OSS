import { ComponentFixture, TestBed } from '@angular/core/testing';
import { NO_ERRORS_SCHEMA } from '@angular/core';
import { of } from 'rxjs';
import { ApiKeyModalComponent } from './api-key-modal.component';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { ApiKeyService } from '../../../core/services/api-key.service';
import { AuthService } from '../../../core/services/auth.service';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { ApiKey, User } from '../../../core/models';

describe('ApiKeyModalComponent', () => {
  let fixture: ComponentFixture<ApiKeyModalComponent>;
  let component: ApiKeyModalComponent;
  let modalService: ModalService;
  let updateUserKeySpy: jasmine.Spy;

  const existingKey: ApiKey = {
    id: 'k1',
    name: 'CI Key',
    key_hint: 'mh_123',
    expires_at: null,
    last_used_at: null,
    created_at: 1000,
    scope_view: true,
    scope_create: false,
    scope_edit: false,
    scope_delete: false,
    scope_admin: false,
  };

  beforeEach(async () => {
    updateUserKeySpy = jasmine.createSpy('updateUserKey').and.returnValue(of(existingKey));
    const currentUser = { id: 'u1', username: 'alice', is_admin: true } as unknown as User;

    await TestBed.configureTestingModule({
      imports: [ApiKeyModalComponent],
      providers: [
        ModalService,
        { provide: ApiKeyService, useValue: { updateUserKey: updateUserKeySpy } },
        {
          provide: AuthService,
          useValue: {
            currentUser$: of(currentUser),
            getCurrentUser: () => currentUser,
          },
        },
        {
          provide: NotificationService,
          useValue: jasmine.createSpyObj('NotificationService', [
            'showSuccess',
            'showError',
            'showInfo',
          ]),
        },
      ],
    })
      .overrideComponent(ApiKeyModalComponent, {
        remove: { imports: [ModalComponent] },
        add: { schemas: [NO_ERRORS_SCHEMA] },
      })
      .compileComponents();

    fixture = TestBed.createComponent(ApiKeyModalComponent);
    component = fixture.componentInstance;
    modalService = TestBed.inject(ModalService);
    fixture.detectChanges();
  });

  it('clears isLoading before closing the modal when updating an API key succeeds', () => {
    let modalResult: boolean | null | undefined;
    modalService
      .open<boolean>(ApiKeyModalComponent.MODAL_ID, {
        userId: 'u1',
        apiKey: existingKey,
      })
      .subscribe((res) => (modalResult = res));

    component.keyForm.patchValue({ name: 'Renamed Key' });
    component.onSubmit();

    expect(updateUserKeySpy).toHaveBeenCalledTimes(1);
    expect(component.isLoading).toBeFalse();
    expect(modalResult).toBeTrue();
  });
});
