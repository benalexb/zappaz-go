import { atomFamily } from 'jotai-family'
import { atomWithMutation, atomWithQuery, queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { errorText } from '@/lib/error-text'
import type { CreateUserRequest, GetUsersParams, UpdateUserRequest } from '@/services/types'
import { createUser, deleteManagedUser, getUsers, updateManagedUser } from '@/services/users'
import { authKeys } from './auth-keys'

export const userManagementKeys = {
  all: ['user-management'] as const,
  list: (params: GetUsersParams) => [...userManagementKeys.all, 'list', params] as const,
}

export const getUsersAtom = atomFamily(
  (params: Required<Pick<GetUsersParams, 'page' | 'pageSize'>>) =>
    atomWithQuery(() => ({
      queryKey: userManagementKeys.list(params),
      queryFn: ({ signal }) => getUsers(params, signal),
    })),
  (first, second) => first.page === second.page && first.pageSize === second.pageSize,
)

export const createManagedUserAtom = atomWithMutation((get) => ({
  mutationKey: ['createManagedUser'],
  mutationFn: (req: CreateUserRequest) => createUser(req),
  onSuccess: () => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({ queryKey: userManagementKeys.all })
    toast.success(t('users:create.done'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('users:create.failed')))
  },
}))

export const updateManagedUserAtom = atomWithMutation((get) => ({
  mutationKey: ['updateManagedUser'],
  mutationFn: ({ userId, req }: { userId: string; req: UpdateUserRequest }) =>
    updateManagedUser(userId, req),
  onSettled: () => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({ queryKey: userManagementKeys.all })
    queryClient.invalidateQueries({ queryKey: authKeys.user() })
  },
  onSuccess: () => toast.success(t('users:edit.done')),
  onError: (error: Error) => {
    toast.error(errorText(error, t('users:edit.failed')))
  },
}))

export const deleteManagedUserAtom = atomWithMutation((get) => ({
  mutationKey: ['deleteManagedUser'],
  mutationFn: (userId: string) => deleteManagedUser(userId),
  onSuccess: () => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({ queryKey: userManagementKeys.all })
    queryClient.invalidateQueries({ queryKey: authKeys.user() })
    toast.success(t('users:delete.done'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('users:delete.failed')))
  },
}))
