import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, convertToParamMap } from '@angular/router';
import { of } from 'rxjs';
import { AppInfo } from '../../../core/models';
import { AppInfoService } from '../../../core/services/app-info.service';
import { AuthService } from '../../../core/services/auth.service';
import { NotificationService } from '../../../core/services/notification.service';
import { LoginPageComponent } from './login-page.component';

describe('LoginPageComponent', () => {
  let fixture: ComponentFixture<LoginPageComponent>;
  let component: LoginPageComponent;
  let authSpy: jasmine.SpyObj<AuthService>;
  let routerSpy: jasmine.SpyObj<Router>;

  beforeEach(async () => {
    authSpy = jasmine.createSpyObj<AuthService>('AuthService', [
      'getCurrentUser',
      'basicAuthLogin',
      'redirectToOidc',
    ]);
    authSpy.getCurrentUser.and.returnValue(null);
    authSpy.basicAuthLogin.and.returnValue(
      of({
        id: 'u1',
        username: 'alice',
        is_admin: false,
        account_type: 'local',
        permissions: [],
      }),
    );

    routerSpy = jasmine.createSpyObj<Router>('Router', ['navigate']);
    const notificationSpy = jasmine.createSpyObj<NotificationService>('NotificationService', [
      'clearGlobalError',
    ]);
    const appInfoSpy = jasmine.createSpyObj<AppInfoService>('AppInfoService', ['loadInfo']);
    appInfoSpy.loadInfo.and.returnValue(of({ version: '4.1.0' } as AppInfo));

    await TestBed.configureTestingModule({
      imports: [LoginPageComponent],
      providers: [
        { provide: AuthService, useValue: authSpy },
        { provide: Router, useValue: routerSpy },
        { provide: NotificationService, useValue: notificationSpy },
        { provide: AppInfoService, useValue: appInfoSpy },
        {
          provide: ActivatedRoute,
          useValue: {
            queryParamMap: of(convertToParamMap({})),
            snapshot: { queryParamMap: convertToParamMap({}) },
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(LoginPageComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('trims leading and trailing spaces from username while preserving password spaces', () => {
    component.loginForm.setValue({
      username: '  alice  ',
      password: ' secret pass ',
    });

    component.onSubmit();

    expect(authSpy.basicAuthLogin).toHaveBeenCalledOnceWith('alice', ' secret pass ');
    expect(component.loginForm.value.username).toBe('alice');
    expect(component.loginForm.value.password).toBe(' secret pass ');
  });

  it('rejects whitespace-only usernames and does not submit', () => {
    component.loginForm.setValue({
      username: '   ',
      password: 'secret',
    });

    expect(component.loginForm.invalid).toBeTrue();
    component.onSubmit();
    expect(authSpy.basicAuthLogin).not.toHaveBeenCalled();
  });
});
