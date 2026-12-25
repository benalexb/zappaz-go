import axios, { type AxiosError, type AxiosRequestConfig } from 'axios'
import { t } from '@/i18n'
import { ApiError } from './api-error'

export const API_URL = ''

interface RequestOptions {
  method?: AxiosRequestConfig['method']
  body?: unknown
  params?: Record<string, string | number | boolean | undefined>
  headers?: AxiosRequestConfig['headers']
  authenticated?: boolean
  signal?: AbortSignal
  responseType?: AxiosRequestConfig['responseType']
}

export const api = axios.create({
  baseURL: API_URL,
  withCredentials: true,
  headers: { 'Content-Type': 'application/json' },
})

api.interceptors.response.use(
  (response) => response,
  (error: AxiosError) =>
    Promise.reject(new ApiError(error.message, error.response?.status ?? 0, error.response?.data)),
)

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const response = await api.request<T>({
    url: path,
    method: options.method ?? 'GET',
    data: options.body,
    params: options.params,
    headers: options.headers,
    signal: options.signal,
    responseType: options.responseType,
  })

  return response.data
}
