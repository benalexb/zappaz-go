import { atomWithMutation, atomWithQuery, queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import {
  chatDraftMentionStorage,
  chatDraftMentionStorageKey,
  chatDraftStorage,
  chatDraftStorageKey,
} from '@/lib/chat/draft-storage'
import { errorText } from '@/lib/error-text'
import { changePassword, getUser, login, logout, updateUser } from '@/services/auth'
import type {
  ChangePasswordRequest,
  LoginRequest,
  LoginResponse,
  UpdateProfileRequest,
} from '@/services/types'
import { authKeys } from './auth-keys'
import { userManagementKeys } from './users'

export { authKeys } from './auth-keys'

// --- Queries ---

export const userAtom = atomWithQuery(() => ({
  queryKey: authKeys.user(),
  queryFn: ({ signal }) => getUser(signal),
  retry: false,
  onError: (error: Error) => {
    toast.error(errorText(error, t('auth:userLoadFailed')))
  },
}))

// --- Mutations ---

export const loginAtom = atomWithMutation((get) => ({
  mutationKey: ['login'],
  mutationFn: async (req: LoginRequest) => {
    return login(req)
  },
  onSuccess: (data: LoginResponse) => {
    const queryClient = get(queryClientAtom)
    // A login that ended by itself leaves the data of that user behind, and this can be another one.
    queryClient.removeQueries({ type: 'inactive' })
    queryClient.setQueryData(authKeys.user(), data.user)
  },
  onError(error) {
    toast.error(errorText(error, t('auth:signIn.failed')))
  },
}))

export const updateUserAtom = atomWithMutation((get) => ({
  mutationKey: ['updateUser'],
  mutationFn: async (req: UpdateProfileRequest) => {
    return updateUser(req)
  },
  onSuccess: (user) => {
    const queryClient = get(queryClientAtom)
    queryClient.setQueryData(authKeys.user(), user)
    toast.success(t('account:profile.saved'))
  },
  onSettled: () => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({ queryKey: authKeys.user() })
    queryClient.invalidateQueries({ queryKey: userManagementKeys.all })
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('account:profile.saveFailed')))
  },
}))

export const changePasswordAtom = atomWithMutation(() => ({
  mutationKey: ['changePassword'],
  mutationFn: (req: ChangePasswordRequest) => changePassword(req),
  onSuccess: () => toast.success(t('account:password.saved')),
  onError: (error: Error) => toast.error(errorText(error, t('account:password.saveFailed'))),
}))

export const logoutAtom = atomWithMutation((get) => ({
  mutationKey: ['logout'],
  mutationFn: async (_nextPage: string) => {
    await logout()
  },
  onSuccess: (_data, nextPage) => {
    const queryClient = get(queryClientAtom)
    // Clear all queries on logout to ensure no sensitive data is kept in cache
    queryClient.clear()
    chatDraftStorage.removeItem(chatDraftStorageKey)
    chatDraftMentionStorage.removeItem(chatDraftMentionStorageKey)
    window.location.href = nextPage
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('auth:signOut.failed')))
  },
}))
