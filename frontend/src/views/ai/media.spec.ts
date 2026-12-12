// @vitest-environment node
import { describe, it, expect, vi } from 'vitest'
vi.mock('@/api/keys', () => ({}))
vi.mock('@/stores/auth', () => ({}))
import { generate, jobInfo, mediaRequest, mediaURL, type MediaOptions } from './media'
const o: MediaOptions = { model:'model', kind:'gpt', prompt:'test', aspect:'16:9', protocol:'xai', duration:6 }
describe('media', () => {
  it('submits the selected format without POST retries', () => {
    expect(mediaRequest(o)).toMatchObject({path:'/images/generations',body:{size:'1536x1024'}})
    expect(mediaRequest({...o,kind:'grok'}).body).toMatchObject({aspect_ratio:'16:9'})
    expect(mediaRequest({...o,kind:'video'})).toMatchObject({path:'/videos/generations',body:{duration:6}})
    expect(mediaRequest({...o,kind:'video',protocol:'grok2api'})).toMatchObject({path:'/videos',body:{seconds:'6'}})
    expect(mediaRequest({...o,kind:'video',protocol:'legacy'})).toMatchObject({path:'/chat/completions',body:{stream:false}})
  })
  it('reads asynchronous tasks, final URLs, legacy messages and failed jobs', () => {
    expect(jobInfo({request_id:'job'}).id).toBe('job')
    expect(jobInfo({data:{task_id:'t',status:'completed',video:{url:'/result'}}})).toMatchObject({id:'t',url:'/result',done:true})
    expect(jobInfo({choices:[{message:{content:'<video src="https://host/video.mp4">'}}]}).url).toBe('https://host/video.mp4')
    expect(() => jobInfo({status:'failed'})).toThrow()
    vi.stubGlobal('location',{origin:'https://local.test'})
    expect(()=>mediaURL('javascript:alert(1)','https://host.example/v1')).toThrow()
    vi.unstubAllGlobals()
  })
  it('resumes with GET and loads protected content without exposing a key in the URL', async () => {
    const fetchMock=vi.fn().mockResolvedValueOnce(Response.json({status:'done',video:{url:'/v1/videos/id/content'}}))
      .mockResolvedValueOnce(new Response(new Blob(['video'],{type:'video/mp4'})))
    vi.stubGlobal('fetch',fetchMock)
    try {
      const url=await generate({...o,kind:'video'}, {base:'https://host/v1',site:false,key:'secret',scope:'a'},
        new AbortController().signal,vi.fn(),'id')
      expect(url.startsWith('blob:')).toBe(true)
      URL.revokeObjectURL(url)
      expect(fetchMock.mock.calls.map(([path,init]) => [path,init.method])).toEqual([
        ['https://host/v1/videos/id','GET'],['https://host/v1/videos/id/content','GET']])
    } finally { vi.unstubAllGlobals() }
  })
})
