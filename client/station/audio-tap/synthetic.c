/* Test-only source: no ALSA device, starts from null. Never install. */
#include <alsa/asoundlib.h>
#include <alsa/pcm_external.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <endian.h>
typedef struct {snd_pcm_extplug_t e; unsigned n,bias;} generator;
static snd_pcm_sframes_t make(snd_pcm_extplug_t*e,const snd_pcm_channel_area_t*d,snd_pcm_uframes_t off,const snd_pcm_channel_area_t*s,snd_pcm_uframes_t so,snd_pcm_uframes_t n){
 (void)s;(void)so;generator*g=e->private_data;
 for(snd_pcm_uframes_t i=0;i<n;i++,g->n++) for(unsigned j=0;j<e->channels;j++){
  uint16_t x=htole16((g->bias+g->n+j*1093)%32101);memcpy((char*)d[j].addr+d[j].first/8+(off+i)*(d[j].step/8),&x,2);
 }
 return n;
}
static int done(snd_pcm_extplug_t*e){free(e->private_data);return 0;}
static const snd_pcm_extplug_callback_t cb={.transfer=make,.close=done};
SND_PCM_PLUGIN_DEFINE_FUNC(rwfixture){
 snd_config_t*s;if(snd_config_search(conf,"slave",&s)<0)return -EINVAL;
 generator*g=calloc(1,sizeof *g);if(!g)return -ENOMEM;
 g->e=(snd_pcm_extplug_t){.version=SND_PCM_EXTPLUG_VERSION,.name="synthetic",.private_data=g,.callback=&cb};
 long channels=6,bias=0; snd_config_t*v;
 if(snd_config_search(conf,"channels",&v)>=0 && (snd_config_get_integer(v,&channels)<0 || channels<1 || channels>8)){free(g);return -EINVAL;}
 if(snd_config_search(conf,"bias",&v)>=0 && (snd_config_get_integer(v,&bias)<0 || bias<0 || bias>30000)){free(g);return -EINVAL;}
 g->bias=(unsigned)bias;
 int r=snd_pcm_extplug_create(&g->e,name,root,s,stream,mode);if(r<0){free(g);return r;}
 snd_pcm_extplug_set_param(&g->e,SND_PCM_EXTPLUG_HW_FORMAT,SND_PCM_FORMAT_S16_LE);
 snd_pcm_extplug_set_param(&g->e,SND_PCM_EXTPLUG_HW_CHANNELS,(unsigned)channels);
 *pcmp=g->e.pcm;return 0;
}
SND_PCM_PLUGIN_SYMBOL(rwfixture);
