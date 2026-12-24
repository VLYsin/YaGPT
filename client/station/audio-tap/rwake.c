#define _GNU_SOURCE
#include <alsa/asoundlib.h>
#include <alsa/pcm_external.h>
#include <endian.h>
#include <stdint.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <sys/stat.h>
#include <sys/random.h>
#include <fcntl.h>
#include <unistd.h>
#include <stdlib.h>
#include <string.h>
typedef struct {
 snd_pcm_extplug_t ext;
 int fd, guard, enabled, live;
 char allow;
 struct sockaddr_un dest;
 unsigned used;
#ifdef FIXTURE_DIAG
 unsigned long transfers,frames,candidate,gate_ok,send_ok,send_fail; int first_send_errno,gate_errno;
#endif
 uint32_t sid, seq;
 unsigned char pkt[976];
} tap;
static void word(unsigned char *p,uint32_t v){v=htole32(v);memcpy(p,&v,4);}
static int open_gate(tap *t){char b[3];ssize_t n=pread(t->guard,b,sizeof b,0);return (n==1 || (n==2 && b[1]=='\n')) && b[0]==t->allow;}
static void stop_copy(tap*t){if(t->live || t->used){t->sid++;t->seq=0;t->live=0;t->used=0;memset(t->pkt,0,sizeof t->pkt);}}
static snd_pcm_sframes_t xfer(snd_pcm_extplug_t *e,const snd_pcm_channel_area_t*d,snd_pcm_uframes_t doff,const snd_pcm_channel_area_t*s,snd_pcm_uframes_t soff,snd_pcm_uframes_t n){
 tap*t=e->private_data;
 int rc=snd_pcm_areas_copy(d,doff,s,soff,e->channels,n,e->format);
 if(rc<0)return rc;
#ifdef FIXTURE_DIAG
 if(t->transfers++==0) fprintf(stderr,"rwake-fixture euid=%lu enabled=%d fd=%d guard=%d rate=%u fmt=%d channels=%u first=%u step=%u\n",(unsigned long)geteuid(),t->enabled,t->fd,t->guard,e->rate,(int)e->format,e->channels,s[0].first,s[0].step);
 t->frames+=n;
#endif
 if(!t->enabled || e->format!=SND_PCM_FORMAT_S16_LE || e->rate!=48000 || e->channels!=6 || s[0].first%8 || s[0].step%8 || !open_gate(t)){stop_copy(t);return n;}
#ifdef FIXTURE_DIAG
 t->gate_ok++;
#endif
 t->live=1;
 const unsigned char*p=(const unsigned char*)s[0].addr+s[0].first/8+soff*(s[0].step/8);
 for(snd_pcm_uframes_t i=0;i<n;i++,p+=s[0].step/8){
  memcpy(t->pkt+16+2*t->used++,p,2);
  if(t->used==480){
   if(!open_gate(t)){stop_copy(t);return n;}
   memcpy(t->pkt,"RWK1",4);word(t->pkt+4,t->sid);word(t->pkt+8,t->seq++);word(t->pkt+12,48000);
   ssize_t ret=sendto(t->fd,t->pkt,sizeof t->pkt,MSG_DONTWAIT|MSG_NOSIGNAL,(struct sockaddr*)&t->dest,sizeof t->dest);
#ifdef FIXTURE_DIAG
   if(ret<0){if(!t->send_fail)t->first_send_errno=errno;t->send_fail++;}else t->send_ok++;
#else
   (void)ret;
#endif
   t->used=0;
  }
 }
 return n;
}
static int init(snd_pcm_extplug_t*e){tap*t=e->private_data;stop_copy(t);return 0;}
static int finish(snd_pcm_extplug_t*e){tap*t=e->private_data;
#ifdef FIXTURE_DIAG
 fprintf(stderr,"rwake-fixture xfers=%lu frames=%lu gate_ok=%lu sent=%lu failed=%lu first_send_errno=%d\n",t->transfers,t->frames,t->gate_ok,t->send_ok,t->send_fail,t->first_send_errno);
#endif
 if(t->fd>=0){close(t->fd);}if(t->guard>=0)close(t->guard);free(t);return 0;}
static const snd_pcm_extplug_callback_t cb={.transfer=xfer,.close=finish,.init=init};
SND_PCM_PLUGIN_DEFINE_FUNC(rwake){
 snd_config_t *slave=NULL;const char *sock="/tmp/yagpt-wake/pcm.sock",*guard=NULL,*allow=NULL;
 snd_config_iterator_t it,next;snd_config_for_each(it,next,conf){
  snd_config_t*n=snd_config_iterator_entry(it);const char*k;if(snd_config_get_id(n,&k)<0)continue;
  if(!strcmp(k,"slave"))slave=n;
  else if(!strcmp(k,"socket")) {if(snd_config_get_string(n,&sock)<0)return -EINVAL;}
  else if(!strcmp(k,"mute_file")) {if(snd_config_get_string(n,&guard)<0)return -EINVAL;}
  else if(!strcmp(k,"unmuted_value")) {if(snd_config_get_string(n,&allow)<0)return -EINVAL;}
  else if(strcmp(k,"type") && strcmp(k,"comment") && strcmp(k,"hint"))return -EINVAL;
 }
 if(!slave || stream!=SND_PCM_STREAM_CAPTURE)return -EINVAL;
 tap*t=calloc(1,sizeof *t);if(!t)return -ENOMEM;
 t->fd=t->guard=-1;t->ext.version=SND_PCM_EXTPLUG_VERSION;t->ext.name="RWake capture passthrough";t->ext.callback=&cb;t->ext.private_data=t;
 int rc=snd_pcm_extplug_create(&t->ext,name,root,slave,stream,mode);if(rc<0){free(t);return rc;}
 rc=snd_pcm_extplug_set_param_link(&t->ext,SND_PCM_EXTPLUG_HW_FORMAT,1);if(rc>=0)rc=snd_pcm_extplug_set_param_link(&t->ext,SND_PCM_EXTPLUG_HW_CHANNELS,1);
 if(rc<0){snd_pcm_extplug_delete(&t->ext);return rc;}
 char dir[sizeof t->dest.sun_path];struct stat st;
#ifdef FIXTURE_DIAG
 fprintf(stderr,"rwake-fixture guard_config=%d allow_code=%d allow_length=%zu socket_abs=%d socket_length=%zu\n",guard!=NULL,allow?(int)allow[0]:-1,allow?strlen(allow):0,sock[0]=='/',strlen(sock));
#endif
 if(guard && allow && (!strcmp(allow,"0") || !strcmp(allow,"1")) && strlen(sock)<sizeof dir && sock[0]=='/'){
  strcpy(dir,sock);char*slash=strrchr(dir,'/');*slash=0;
  int dst=lstat(dir,&st);
#ifdef FIXTURE_DIAG
   fprintf(stderr,"rwake-fixture dir_stat_rc=%d dir_errno=%d dir_mode=%o dir_uid=%lu euid=%lu\n",dst,dst<0?errno:0,dst==0?(unsigned)st.st_mode:0,dst==0?(unsigned long)st.st_uid:0,(unsigned long)geteuid());
#endif
   if(!dst && S_ISDIR(st.st_mode) && st.st_uid==geteuid() && !(st.st_mode&077)){
   t->guard=open(guard,O_RDONLY|O_CLOEXEC|O_NOFOLLOW|O_NONBLOCK);
   int gst=t->guard>=0?fstat(t->guard,&st):-1;
#ifdef FIXTURE_DIAG
   fprintf(stderr,"rwake-fixture guard_fd=%d guard_stat_rc=%d guard_errno=%d guard_mode=%o\n",t->guard,gst,gst<0?errno:0,gst==0?(unsigned)st.st_mode:0);
#endif
   if(t->guard>=0 && !gst && S_ISREG(st.st_mode)){
    t->allow=allow[0];t->dest.sun_family=AF_UNIX;strcpy(t->dest.sun_path,sock);
    t->fd=socket(AF_UNIX,SOCK_DGRAM|SOCK_NONBLOCK|SOCK_CLOEXEC,0);
    ssize_t entropy=t->fd>=0?getrandom(&t->sid,sizeof t->sid,GRND_NONBLOCK):-1;
#ifdef FIXTURE_DIAG
 fprintf(stderr,"rwake-fixture config guard_fd=%d allow_code=%d socket_fd=%d entropy_bytes=%ld entropy_errno=%d\n",t->guard,(int)t->allow,t->fd,(long)entropy,entropy<0?errno:0);
#endif
    t->enabled=t->fd>=0 && entropy==sizeof t->sid;
   }
  }
 }
 *pcmp=t->ext.pcm;return 0;
}
SND_PCM_PLUGIN_SYMBOL(rwake);
