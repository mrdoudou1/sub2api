// @vitest-environment node
import { describe, it, expect, vi } from 'vitest'
vi.mock('@/api/keys', () => ({}))
vi.mock('@/stores/auth', () => ({}))
import { mediaErrorMessage } from './gateway'
import { defaults, mediaRequest, sizeLabel } from './mediaOptions'
import { generate, generateImages, jobInfo, mediaURL } from './media'
const o={...defaults('gpt'),prompt:'test',size:'1536x1024',aspect:'16:9'}
const conn={base:'https://host/v1',site:false,key:'secret',scope:'a'}
const video={...defaults('video'),prompt:'test'}
const ref='https://host/img.png'
describe('media', () => {
  it('localizes moderation messages and preserves unrelated errors',()=>{
    expect(mediaErrorMessage('We’re so sorry, but the prompt may violate our guardrails around nudity, sexuality, or erotic content.')).toContain('裸露')
    expect(mediaErrorMessage('content_policy_violation')).toContain('内容审核未通过')
    expect(mediaErrorMessage('HTTP 504')).toBe('HTTP 504')
  })
  it('labels image tiers and orientation without changing API dimensions',()=>{
    expect(sizeLabel('auto')).toBe('自动')
    expect(sizeLabel('1024x1024')).toBe('1K · 1:1 · 1024 × 1024')
    expect(sizeLabel('1440x2560')).toBe('2K · 9:16 · 1440 × 2560')
    expect(sizeLabel('3840x2160')).toBe('4K · 16:9 · 3840 × 2160')
    expect(sizeLabel('720P 16:9')).toBe('720P 16:9')
    expect(defaults('video').protocol).toBe('xai')
    expect(defaults('grok').protocol).toBe('xai')
  })
  it('submits the selected format without POST retries', () => {
    expect(mediaRequest(o)).toMatchObject({path:'/images/generations',body:{size:'1536x1024'}})
    expect(mediaRequest({...o,kind:'grok'}).body).toMatchObject({aspect_ratio:'16:9'})
    expect(mediaRequest({...o,kind:'video'})).toMatchObject({path:'/videos/generations',body:{duration:6}})
    expect(mediaRequest({...video,protocol:'compat'})).toMatchObject({path:'/videos',body:{seconds:'6'}})
    expect(mediaRequest({...o,kind:'video',protocol:'legacy'})).toMatchObject({path:'/chat/completions',body:{stream:false}})
  })
  it('sends GPT edit inputs, the mask and 0% compression without leaking other fields',()=>{
    const r=mediaRequest({...o,format:'webp',background:'transparent',quality:'high',compression:0,
      images:[ref,ref],overlay:['data:image/png;base64,AA=='],count:4})
    expect(r.path).toBe('/images/edits')
    expect(r.body).toMatchObject({output_format:'webp',output_compression:0,n:4,quality:'high',
      background:'transparent',images:[{image_url:ref},{image_url:ref}],mask:{image_url:'data:image/png;base64,AA=='}})
    expect(r.body).not.toHaveProperty('response_format')
    expect(r.body).not.toHaveProperty('input_fidelity')
    expect(r.body).not.toHaveProperty('duration')
  })
  it('checks incompatible options and invalid dimensions before submission',()=>{
    expect(()=>mediaRequest({...o,format:'jpeg',background:'transparent'})).toThrow()
    expect(()=>mediaRequest({...o,size:'custom',width:999})).toThrow()
    expect(()=>mediaRequest({...o,size:'custom',width:3840,height:3840})).toThrow()
    expect(()=>mediaRequest({...o,count:11})).toThrow()
    expect(()=>mediaRequest({...o,count:2,delivery:'stream'})).toThrow()
    expect(()=>mediaRequest({...o,format:'gif',frames:17})).toThrow()
    expect(()=>mediaRequest({...video,duration:16})).toThrow()
    expect(()=>mediaRequest({...video,images:[ref],duration:11})).toThrow()
  })
  it('supports GIF, SVG and custom sizes',()=>{
    expect(mediaRequest({...o,format:'gif',frames:4,delay:100}).body).toMatchObject({frame_count:4,frame_duration_ms:100})
    expect(mediaRequest({...o,format:'svg',svgModel:'author',svgEffort:'high'}).body).toMatchObject({svg:{model:'author',reasoning:{effort:'high'}}})
    expect(mediaRequest({...o,size:'custom',width:1536,height:864}).body.size).toBe('1536x864')
  })
  it('serializes Grok editing and generation with the published protocol',()=>{
    const g={...defaults('grok'),prompt:'change it',model:'grok-imagine-image-2.0',resolution:'2k',quality:'medium',response:'b64_json'}
    expect(mediaRequest({...g,images:[ref]})).toMatchObject({path:'/images/edits',body:{image:{url:ref},quality:'medium',resolution:'2k',response_format:'b64_json'}})
    expect(mediaRequest({...g,images:[ref,ref]}).body.images).toHaveLength(2)
    expect(mediaRequest({...g,protocol:'compat'}).body).not.toHaveProperty('aspect_ratio')
    expect(mediaRequest({...g,protocol:'grok2api'}).body.aspect_ratio).toBe('1:1')
  })
  it('uses video 1.5 frames, image guidance and voice IDs',()=>{
    const v={...video,model:'grok-imagine-video-1.5',images:[ref],first:[ref],last:[ref],keyframes:[{images:[ref],time:2}],voices:'eve,leo',audio:'on'}
    expect(mediaRequest(v).body).toMatchObject({duration:6,resolution:'720p',image:{url:ref},last_frame:{url:ref},reference_images:[{url:ref}],generate_audio:true,reference_audios:[{voice_id:'eve'},{voice_id:'leo'}],keyframes:[{timestamp_s:2,image:{url:ref}}]})
    expect(()=>mediaRequest({...v,resolution:'1080p'})).toThrow()
    expect(()=>mediaRequest({...v,protocol:'grok2api'})).toThrow()
    expect(()=>mediaRequest({...v,keyframes:[{images:[ref],time:6}]})).toThrow()
  })
  it('sends only legal fields for source video editing and extension',()=>{
    const src='https://host/video.mp4'
    expect(mediaRequest({...video,videoUrl:src,mode:'edit'})).toEqual({path:'/videos/edits',body:{model:video.model,prompt:'test',video:{url:src}}})
    expect(mediaRequest({...video,videoUrl:src,mode:'extend',duration:3})).toMatchObject({path:'/videos/extensions',body:{duration:3}})
    expect(mediaRequest({...video,protocol:'grok2api'})).toMatchObject({path:'/videos/generations',body:{duration:6}})
  })
  it('returns every image in order, not only the first',async()=>{
    const mock=vi.fn().mockResolvedValue(Response.json({data:[{url:ref},{b64_json:'/9j/AA==',revised_prompt:'updated'}]}))
    vi.stubGlobal('fetch',mock)
    try {
      const all=await generateImages({...o,count:2},conn,new AbortController().signal,vi.fn(),vi.fn())
      expect(all.map(i=>i.url)).toEqual([ref,'data:image/jpeg;base64,/9j/AA=='])
      expect(all[1].revised).toBe('updated')
      expect(mock).toHaveBeenCalledTimes(1)
    } finally { vi.unstubAllGlobals() }
  })
  it('renders partial frames separately from the final image',async()=>{
    const raw=['partial_image','completed'].map(type=>'data: '+JSON.stringify({type:'image_generation.'+type,b64_json:'AAAA'})+'\n\n').join('')
    vi.stubGlobal('fetch',vi.fn().mockResolvedValue(new Response(raw,{headers:{'Content-Type':'text/event-stream'}})))
    try {
      const preview=vi.fn()
      const all=await generateImages({...o,delivery:'stream'},conn,new AbortController().signal,vi.fn(),preview)
      expect(preview).toHaveBeenCalledTimes(1)
      expect(all).toHaveLength(1)
    } finally { vi.unstubAllGlobals() }
  })
  it('uses strict Grok2API 3.2 video objects with no unsupported parameters',()=>{
    const options={...video,protocol:'grok2api' as const,model:'grok-imagine-video-1.5'}
    expect(mediaRequest({...options,first:[ref]}).body).toEqual({model:options.model,prompt:'test',image:{url:ref},resolution:'720p',duration:6})
    expect(mediaRequest({...options,images:[ref],voices:'eve'}).body.reference_images).toEqual([{url:ref}])
    expect(()=>mediaRequest({...options,images:[ref],first:[ref]})).toThrow()
    expect(()=>mediaRequest({...options,images:[ref],prompt:''})).toThrow()
    expect(()=>mediaRequest({...options,images:Array(8).fill(ref)})).toThrow()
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
