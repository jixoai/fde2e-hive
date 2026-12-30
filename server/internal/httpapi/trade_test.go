package httpapi_test

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/mldsa"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha3"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Golden vectors for the post-quantum E2EE contract v2 (change
// chat-contacts-e2ee-messaging; fixed seeds 1..64 for ML-KEM-768 and 100..131
// for ML-DSA-65, cross-checked against @noble/post-quantum 0.8.1). They pin
// the fingerprint formula, canonical confirm string and ML-DSA-65 signature
// verification; envelope shape is checked with a real KEM/AES-GCM roundtrip.
const (
	goldenAccountID    = "0ec0a7dc-edde-4197-8cf9-49b29a4aa819"
	goldenKemSeedStart = 1
	goldenSigSeedStart = 100
	goldenPubEnc       = "" +
		"ZZcX3rK4Z_wjl9whLPCrNeV0d_eVAlc_bPa0G1iQSrx81Vd8YdiipxF1FLmQUMKrxvoVvwajS5iwxCpARGsUNIAweDN_C5ciFbyy" +
		"MwWtpZjO2HOmCmAsT1t1PcUqGVF0njZMLOextZc_riGIVykedsawv0kMlrkhwyG5P2h6bVzASDo6wHE7LgyoEnezoUgEwwGe3DGM" +
		"8jezKdWmYKUI_UZm--UsgcuEbZnHb4xVKVRvDCQhwDUXN7ePYgcE8hA0spRJpOuX6OLM3Wi0DXGubcBQx0u6MswKZHADTNot91aa" +
		"-cOPtVRTiYRVXUxV05MHVMGgOgdedvZU1snNDiF-ChdV7YlUtxvDCSGSawqkTRe71ciRhIck3exl7YWEvUVobbp0NOXFlokFO6dd" +
		"KWRl1NicmXV6YxunCFlnX5rPGZmOcgEOWWppOcZXpVk51uu_tvjDFVQl9CufNOQuhRRn95A_ivI9N5cfChfALeaNUCEU8uhaMIhb" +
		"r5CwHpmsZslpCJAlcxAqMLeVOwAfRxoOzswn3_cBIoRWVaworkydO0qx30LG6Ch7ehYMcQdDwyaSrthSwhLIj_g36yQweQelhcNr" +
		"dAAjFxF8NdYQpniRN5aZAMoiI7lIU5p0Z_MvHLogh8RMX0y1Kgu_z5mO3JZCKucZGlo0ZBdZxkHBhBtYYvh8kksl0xclkIA1lMK0" +
		"KNFDFRSJhEpJOQZg_AK9NfwH_CsX9hxwNxuWmOi-vvN_oCKc5uU5wgEY4aWPB3mpxHyOrUF_oLqXKggjk5NpLIBO88l5nFsoUogS" +
		"hBNPrAMcJiDHPMZvnbrLs6mcaOa7I6JfwmbHr_EIAyQiDZdhTPkTACqRUcBkHNmm6mGQUlMYOmmGoVSOqhNmPCLHZswsuLF0moGE" +
		"gna-3Ph9CZER9WDMUukLCRcE1dUKL0lUmPRpLcAnKCCkXWiUanufOXMNHgizt5OLMQdH7tLBFsAFZBxRz7tDr8eZwbWviiUa-sKP" +
		"RSCeU4RAggVcURYl-6PC19SssnpfWEFouHhhDnCEpGJl-8iZM1RfAmaoPNwlAhMgYhcD7ExyueuO3GZJyGi9iDQs9OA9--AcKjNy" +
		"IZpygPfG8Zq7wPBEw9Ut9SZWolEq1wd1-itqeQYgxJUVe_hU0aO8JBtglUwVZMO0Takeu-HNRLJnO3wjureMhPdB2qoXaAZ5WacP" +
		"aDtmliFJeGlA4bQ517SPbRpJ7NV2amCVFGuyokkOwodGQ9mux5gZUTXBolMwH5yQADTC8FQSOqbGVpizbexrA7IOkhizb2opoaKY" +
		"I_XDQ5JeEMsVOxGDZRgsvNzOYCm7hukzecB2kUvA-OwwLTBGGvcL1BoK9CuLAkldPKMHhXzB64xYbAI6ipMBt8u9ERNKaMJreeUI" +
		"F6GV0CaALuMfmAag8FIrxpsHecNg4tkf1ydz92w2REOqacJGQPupvfJb_ZlvGyBR_YtCfpoVioaIpsNwJ7hpBXWpqMgptRjLBbVf" +
		"g2O3RFZxuFGfdxRH6yW8oDN0UWRMh7ADqGtmarEV6O-PhBZVrqjVLFZAtzxjarvrHPzzoYwSgZTqZJ4"
	goldenPubSign = "" +
		"hSNZHQdl7o9ltMY66e-O4jfer0qFKYOopCiR5v2EvzV9-tiF47LI-1tHKgRBA-lOGT1U2bPa_PXSdU7dX0hpxAVRFYNi69rfAe1q" +
		"qgMlQBz-CjjTmQayr1whNoDVaOvXMtC8k-9COlCqNyp0IXhpTPBRPdre78c-qP0VQrwOz9fBooEQIqHMsVnEMumkyrEKKDaawwmG" +
		"1jkTQh9BEt3OqMnahokGeJMOZOuAGnX3tE2jVtlLrirRy--dplDQp5N3o_apIVvPJfvLKz9L0biE8l6QHp85zlaZNbvKbIltwHrt" +
		"mnJ0vXsxBDO18l2M8WkEKevk_ArfABISAzZG_x3evIzGPI19YeW2Sl0MSfGEG5AloNKi09-4GE5M15CvQIVlUS5IeLyn4Tb7utcI" +
		"GCi1IxbXupCuuJk9JkxihlqMUHnYC-nHQQ2hlpTesOWENIcSyrRc61vZqbihWhdO6QFuuYmF0Hk0NBuH4he61l-7PQhxOoj01FKK" +
		"eXTvcotIBbbNkL4zYkzAiVMjVuNlZ1j9i2_v0IJbI5E085cSaI34uhV-FbdPx5v7fVkIlcufbo2ti_BgXrmATlj8hl6GLcTZTKH4" +
		"kY6mPXiUD2c4ERlfyDzbhNZMboyUs-xvuhytQiTZa4CyA78lk9rJHG-gLQrQQKpEwSCXFO42txByn-NbvPah6YCCiGEjZNlvytEL" +
		"kkHWxasuxre-9Pk95c5WERdxAqI6POEhnOnoCjOoMV_UQuWviNpwgkTSLZiQwxnecwvHJkEwsEAuw1qylXSmovWhlQa83Av0ukqM" +
		"TsVs9SOSISZoOGC8Xt3Bnk3qL6fsNmzZxaaKoCXx6yTZ7qKK4Aiqe2hSsGxCmKb0Tnqtqykqu9uLZstfJIxZ6sviTcj89QnVgeea" +
		"VlwIRR7fWrcLzX0SaSnezZaCsrTy4BcvwG9-6HxVYMqj89U0WgoN7KL8QqfkhuFDWg-SJNJ01E1S9OpPHd4t--zzj3id-J1ifCru" +
		"yJLxghloVR2wDYH0ubQ0PUdA9pHi95_51Tuvai21QnXrJ-FCpsSd_9-ifVEpElKLsSX7PoTxxIrAI5HyiPXbdHzY7p0AJJJB8njF" +
		"HP1vb73XWUVvx9HK9klUVrpdKDoDeql3bYyOlS8_AqtM7-0k451bV5bo8r6W8PEV8qIAyaY-rhksmphuTsZgn8TKP75wa2L7U0Ty" +
		"oxRTWDrjgrLzCq1wqkt6n_qBMJ8IDjbGlMCeKVPMHcmtKT0x38aCCTI1ylrHcEp3jKDXnOY3-3h-b-5jvu3rXejwtow4tLaQdSOr" +
		"nq66MrB3mcThEWYiKzBqXk_CNqk3N259FIppaRb81htbKxa6irp5BE0Rwnl_iq6rqV5JTxCVzk6VF0v21jPuhH99ajL1J7L6b9jb" +
		"jofhMyiydha2rkPMgKmekoxRWz0t1w6crzjMCnWCwEOIFIVC3VQkbUMTmDToZ7FCrQvf70qs6UtzWvooJfwgtOVt_sho7XfOM_6W" +
		"huESGnkwokxno4o791ylx0LT1yMwvwtsTBHIOsWv0k5cnhkH1vkRy637WWmFGp2fNabg7mrrl107ZW_G-xbdl_4CPjmcOkDYz8cg" +
		"xHGu3FJW0MwmtBsFjB0VXCGch3a2ivhXkVsKlsnqo88eswG7mlXWn1M4VjN7409nMfaHc-L1_b74L91aW2mumiR0rHLPSdpaygsW" +
		"nkAloqUo7vj7rc_WDGdQO_3WTcGvMU_yFMRCT5kpIw-ocTPeAjt621wEXlfxGshCZv2v2n-K6lBG3YXkW1V0n_Ee71D387Xuzd_C" +
		"IjEg_XJqLMKPqmQVa9Nf47qITEP3oFPh1mDnpOW6oiI9T4Z3_NSp5W5BqvP7IJSZSysVKjUx2YQk1o2bEz5UszTcz0Cddc1ULL19" +
		"LbOR4jQaWlTgnfya6cNY_aEo-9twAGhuaFW6RLOGU1m3l3TmL5_XR0mv9uiz4GeM8DRD7ppTaoyyv_uN4LDVmGZ45Zo7_cvMCdqQ" +
		"yLgdwalVUNJfCrQpUMZAxBD-oH4CgBsBv63XWzuoWj7b0uM89xK02qUuclsCGrxwzUwOyIRY_JoeKgwpyy3UNlixG5jfZz2xz9WY" +
		"CvEOQy3kJF1mcNnBXb9hEYGCdlsAs0s0nfCCmGWBhiUcY-YvxpbR2lhMjlOQ5EMiICqy7uHbkSTR1O4yOnEezJYYn2O8GBn2WqhP" +
		"5B4IDJ_nVtSUlaQqqVD7xLul8_QWrTjGGw77RwpFUEQOCks-6muQW0CFS4698Tm7bf92XFXdKr20A7ZOagYNhqG5E_1bFWl4F7pF" +
		"S6ebZvVMjcbnacl_l8I01xqDbYM72U-SjNwmKNGi3piDiTjYnSjV9ar_5E1W3FTDtPUOA5BXSu9GnhsPIko3lZMQSESJb3jaTnZT" +
		"j5Nt3m2hOZNkYFUNbIanGsuVAGth-qS6R3YcSWuRwK5p1vgMQpWJjAO7SpBVmz6b6cdkf8lz-MVPXPGxj_b6vJ5xg5_3Q-MQuKBb" +
		"MJ9DoUrrtmR1IGoVULsvfIO78eW9fAVBEcvyB2si6h3FtZb_6_BeUw3gEmBAg9ubf_uObhCGUAmEC-BRDPoIYPxcZ8vGbkakwiIu" +
		"cx0"
	goldenFingerprint = "Y1nVIb9DK-YQPp6qk_hh8Q"
	goldenCanonical   = "fde2e-trade-confirm-v2\n0ec0a7dc-edde-4197-8cf9-49b29a4aa819\ntransfer\n0ec0a7dc-edde-4197-8cf9-49b29a4aa819\n11111111-2222-3333-4444-555555555555\n1234\nnonce-abc"
	goldenSignature   = "" +
		"XM0vPvl97dqClQDDj-OUvuJ3XTt1SXQqlXcvFpYEW9YPYKV-xst8OOMiJcDNaINwFH44554wbYr16LD_ROkhfAKlFc5suWu8kW-l" +
		"wnIZ72LpBCp0iYDb88oswlRgXAeA1TULmtWHuM3aXZb_nDwN-4ZFbhfm5Qlw4ZbH0aRdvVqPglGZUctmBaQ3hIStzv4wgQFpB8Rf" +
		"H7-c62hf6G8e5qpOIOMU0o3MZNjDffE5njv8w5-PqFzn3E1qaHxSiFj-wXeUFUQhV8lV8pSZS0g_F7XvBIrTUut_-JIXawz_vylR" +
		"QowUiluB1DOZB2eZbDb1DgcO6vP4zZqz5-dr7-ETckGQjpgO4qHcce_-bhINaqSNTSUyIm_WCw9ChZHwXtONJVHzcoTAYylKs-mV" +
		"qI02r0vT-d-zO0-usNTrXAG9VR9tqzxeKYzPtsY00Gu5GS1M6PJ3l9KItSUzYB2olF7eB_yDzkHmk8-J0HUujqJizdd9u61v14gl" +
		"x05ZHMSyVR3vPOsyVIRbcFBshE8bG6tA-9Vkz-EO8mTyFA2n0tQa1i_evNeWNaOg2JC8M9j2VxSWRUzKN7BpOb2hLh0JVLIyvXm4" +
		"b405SNp3pYmX2LLQrXeWpKuP6MK9LS9aeIfDcs2tdc0ElUDPtVkVz3-RRe3iNtTLynupm8PJQ82mw1YtCPrKifRmcN_TBgA6X6lS" +
		"2M_vQeR8b4_06lTktTMSQypRvf8rDkllMDoM-ZNm9j3aFRC_QpJhJUErt9nfqfVe7ci3e-mrp8e-SWJei22NlsfE1DqCXkDhzJjr" +
		"HG0JGUaHXPlAX96vMN0ql0ZORaiHOgQ0Vbw5n2FpEZgXPWpaR2RLyUH1U18JEJozGxcwJOIMfzVtNzf4XFAGUZXuP4rKuFcyhsdE" +
		"_iCzRfZmOLRe_8g0prb-cJR0NinThYO5IiIvLk6oLwm8gBXR18U3ZI_MfCzuFKJHPOFgk1GHrz-jqDekEZFQSWf8ubNphBGeJq4A" +
		"hjO4YjA1isiG84oOSee8tKGlQCFhEJjnkbtHSR2lpe7DFfq1NVNd498KbB-v0SA866PrDv06EvhXVyAK09tqnlNassANhRPHOYQf" +
		"MN1KdpaHE1uHwB1n_reL7jUx9UehAETm0P6nofk_XJDneq4TLLvqHYxapCeRK-6fE5pAcLIaZef18ATDIjRTVYoB2oDalakgeQTl" +
		"cdy8ey3HM98ey_pLbmpysri_Ipb-HKZGsviGp_fOxq8S-MAvPd99hqakTuKKt1g_QRI7IMMsx1JKdpzTxO104RWa8rbMoBO8hApF" +
		"tgNEqSJ-KyHRw0lfnPwnNHTuRbUZR51qnP9OmXDGdRvUVZ0hmPHjgf0bZ5SYLuBmaoc1_XXa6szpxpvW-kIdItXvNqEifl2xWpxx" +
		"TAOXkw2rP3yhvmnyfANQ33DE4TOoQYRTwqAWmCsStmQuEM0yY9muMWSG2G_GBgYGFyPNzIkQ5kW4ZxQVJkt2UiDC2hWnoWq3h9--" +
		"OvrpYjAGS3GYvGT0qOEmB7YTQASykiRcH8zA7ypSMZp_vbwEBoIYTtnBBLlxZkFefASiaHWQw0rjlz6FuVjriiDDraF3HwbUhvJ5" +
		"TBAk4evs7jN3nF9R6yHDIt-soRg-WebaxlJ3LAc_UwZcyFa4QxM_LqjE9LLVb37AOyUjtYiSRPDgUwPq0ct1HOKulyIPKhEucmyX" +
		"r7TpEaloOwpvoYj3qqxIfd12dHHl2JkavH97O-YKSU2AwQKBOYmf9H3dBhYfYyyWOyGJ_geejyJ2o__uYBEaaPmHuD7GGJg4ppug" +
		"OxDnREHXTkv1tO_XK12GcU0RsGZE9xjlfx_JdZrDWzC-S1yqJPg2ckqZOhJcGNhbqLrR18wFKBgBkELH7RHcS4yeN__Pq_uKwvC5" +
		"dzM6U3wU-j1ZfBQ5h3THLg8zRtvHuo5U9GzRGOfkEfUA1yynd5eCDMpVBIRal1B9XmiT-xWZ6dXRYVUjdfgteA1FuIzcAPJvfVgI" +
		"QGyZz1A8XXcOqwEfjGIj_qn9wj4AGgRjxDSN3f8e_CJV1niBFF50chry39itGW-6WIuzr4GCnjZIOil9SbsGU89RsFgJjpPxSU0Q" +
		"_w1WXcQ5LsovNmpyw9EoJACfbV0Q7iV_n7-M6DEgktGRPI3sYyy7-lk-qidWWYWBdHXRQ-lMfEyHov0jLtE0ngcBMEhfW97cM3jZ" +
		"OO2EIbapfVkb9xDdeF-TIl1HFOWaPZgOIhsYs52WONKqjkmlWj5C0-bwzdC0QTdjewQKJLilsTD3y9m3WyrkMIxW-D5Vuk4kWq7R" +
		"wsURIuedVnKP10XUtUERObrTunXoCdjxBUApEzqOQGjxkUqm2bUldfjMEVDENKk3Yi7JfO1G2930lxWgMBOo3pyNvfiQcfnGS8_Z" +
		"hYrEBEbsPh-VNHCdALU9dK1_pOgcO4DDugvPhWhwF4bkpqwTTAej3phDF2TEYCVaaVJVKi1h6PjkjzW84beYX5bf78LJE85Wq2uf" +
		"lNAWhSs0KceYhU8PUYAhnpGqvUUs1fCvfFMxkPO8fQOVfHKOwg6SFi4CqXqzDpFgDQYR0X7x2-pLslThPSx3yZ3GImWPtkz-Xnf9" +
		"HJVyJ2vLxU5MpX8QHqoaOgDNzHKeaqpVRE5083KybnDE0FMsNBJ3Sni5jdRfIuppA8AhGlNwMl8-8kEIE5nK_2MlPvUDG_Rllhnm" +
		"UffJJSfb9Mi_csDUwrDAcsA8usP7mG-zPXFnZSxekFRKy38wBHOw7AsGySgxOUTvE8zdaNocbV4LQicOm2i_N5gQOvdAp5OUu6xP" +
		"blAyvWiHUL4eA-LqMeTmqDvlkXX-nwgnFQ5_TzY49ANpwhCetDyJWTWtDkXZYXjUX1cVD3wDYvxEXGyZc13RYcgwcUNoOMXVZntE" +
		"dqZRaFc3-_3XO72-YXtsDpqYqXr25_RRFuNOl69HfUNhzyeISUrAfwGtf400-sxNNelmWaaT6X1KfYGndlhdd7r_VIiiRA1U09h5" +
		"IGRt-t7pN8vQ4IYs1kycDrpcFsBQjTcxxFw_yDpikHpPeMvhDMggKNOCMHpabHkzOJ9rc3VFQp5Y11jeeJnIO1gDjGG8bvZaLhY8" +
		"sE2rE9MI60VdYkMDj-_tXxNHNyuFpci3ynTBDaClxoQb4SMhIMhM0zzwm2kbdcF3rr0JFiKhz5o_be0GP1qGDEmjK4u9V-mCpYGF" +
		"Bf-HbEB2NcY_-Eye4IiRiZNYIOoo7Da-yNataI62afGf_1HRlrP6ThiYeuWY4cUmzTubA7omqnKQBj7PogoB0DMEqoSnL9Q3QQpa" +
		"5wtCChZ4riz_mmwxNmhtvMWbijfL40E57OxJp5ymSrACRwfWOXo2yEvjzppk0ycvrIb251lhgbm8NLVYBoMB5ZNkMGEHQZ5L4QcQ" +
		"WQpf407O5H1fX38THFfS2xliUxMR0S5N88lS_UuMhn0mhl8ggfc87lQF95OV3q_c91XeFHOByhpLDu-36XUu5zYZFf7dZIkro0Vy" +
		"L0LIbNL38VUvaci-F3jao49vGg-0sQcAj_QDhlzzRy8qFR68uycglmon1zeptTlFE7vbIOi5N5yN9nf1apjZJY0frZfPsW13VvHE" +
		"AEg512qjFrlhNk9YImqZhDZbOv9cYERxj1SZye9l26n9veW7C_61Gzh0nGWH_uvd2SqAtu72FgzBPqTghZ457qa7_IlO0_Vk6qCT" +
		"LLdOCv5rxkkZ76aZcG62eB6QpscS1ts32_CoXZ_9JDPUrbuJ357TKIDiFCvrLdF-WZP7fuZq8773vyl1jIDobBW7d1vbQzjfNPW_" +
		"TIEZUZWe8IVurQMuEsp30abuDbwpog1OJLENQPZey-yxA7Umrp2R5cbk1wrhyGBeDqMhz5sQ4k1ad-bdjke-dtZTl2DiMIT1ormI" +
		"5YXS_9FplXArw2_xMPJKqVIWniuwS0jEiU2nkFSax0uECnqECdLEPCw5Cvgi2MH3ZmFHaRXspqpoEscg6PUYQkLkZ7GHPeOOgeYM" +
		"iWZN65eJ75WDWRuguhA7PKDqg42x1lkmiVucQoG2fmaoKYLHbrMMgDG5gwEQZ-ibkLpFn8cdKAx-wIxqbNFPJ35XEM_t97S6Lykv" +
		"-4KM2ycDiJKMTWmWCygjoyZ8gLFZkg6sebke0EqSoLbHarR6SZxGnT8xZSXSkr5gmpH3s_crdV9E0u3iklJzbt35daTCcqhn9Pkl" +
		"5SPSbO9lzasQASBAofDJ5SdY9J-Ks7b_ViwIM_vlscEqdy0iHBX6Ese71wWH9jSwvTzr07gPqwX0Xomc0xH2rnJinwIcXa4I-6zC" +
		"Ki2eSlPnRkWjFPESFzf08S9ndDZx1gABECYuPWNphrPb4P4cIVVslgZsh5zxKEtsjdHY-xAkQK-04-7bAAAAAAAAAAAAAAAAAAAA" +
		"AAAADBEWHSQl"
	goldenEnvelopeAlg = "MLKEM768-HKDF-SHA3-AES256GCM"
	goldenEnvelopeAAD = "fde2e-trade-envelope-v2"
)

// tradeTestEnvelope mirrors the server's v2 envelope JSON shape (the test
// package cannot import the unexported server type).
type tradeTestEnvelope struct {
	V     int    `json:"v"`
	Alg   string `json:"alg"`
	KemCt string `json:"kemCt"`
	Iv    string `json:"iv"`
	Ct    string `json:"ct"`
}

type tradeTestKey struct {
	pubEnc   string
	pubSign  string
	encDK    *mlkem.DecapsulationKey768
	signPriv *mldsa.PrivateKey
}

func tradeSeedKey(encSeed, sigSeed int) (tradeTestKey, error) {
	seedEnc := make([]byte, mlkem.SeedSize)
	for i := range seedEnc {
		seedEnc[i] = byte(encSeed + i)
	}
	dk, err := mlkem.NewDecapsulationKey768(seedEnc)
	if err != nil {
		return tradeTestKey{}, err
	}
	seedSign := make([]byte, mldsa.PrivateKeySize)
	for i := range seedSign {
		seedSign[i] = byte(sigSeed + i)
	}
	signPriv, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), seedSign)
	if err != nil {
		return tradeTestKey{}, err
	}
	return tradeTestKey{
		pubEnc:   base64.RawURLEncoding.EncodeToString(dk.EncapsulationKey().Bytes()),
		pubSign:  base64.RawURLEncoding.EncodeToString(signPriv.PublicKey().Bytes()),
		encDK:    dk,
		signPriv: signPriv,
	}, nil
}

func newTradeTestKey(t *testing.T) tradeTestKey {
	t.Helper()
	var encSeed [mlkem.SeedSize]byte
	if _, err := rand.Read(encSeed[:]); err != nil {
		t.Fatalf("generate enc seed: %v", err)
	}
	dk, err := mlkem.NewDecapsulationKey768(encSeed[:])
	if err != nil {
		t.Fatalf("generate enc key: %v", err)
	}
	var sigSeed [mldsa.PrivateKeySize]byte
	if _, err := rand.Read(sigSeed[:]); err != nil {
		t.Fatalf("generate sign seed: %v", err)
	}
	signPriv, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), sigSeed[:])
	if err != nil {
		t.Fatalf("generate sign key: %v", err)
	}
	return tradeTestKey{
		pubEnc:   base64.RawURLEncoding.EncodeToString(dk.EncapsulationKey().Bytes()),
		pubSign:  base64.RawURLEncoding.EncodeToString(signPriv.PublicKey().Bytes()),
		encDK:    dk,
		signPriv: signPriv,
	}
}

// sign produces the deterministic ML-DSA-65 signature (extraEntropy=false,
// matching noble's `ml_dsa65.sign(msg, sk, {extraEntropy:false})`) encoded as
// unpadded base64url.
func (k tradeTestKey) sign(t *testing.T, canonical string) string {
	t.Helper()
	sig, err := k.signPriv.SignDeterministic([]byte(canonical), nil)
	if err != nil {
		t.Fatalf("sign canonical: %v", err)
	}
	if len(sig) != mldsa.MLDSA65SignatureSize {
		t.Fatalf("signature length = %d, want %d", len(sig), mldsa.MLDSA65SignatureSize)
	}
	return base64.RawURLEncoding.EncodeToString(sig)
}

// encryptEnvelope builds a client-side v2 envelope for the key's KEM public
// key: ML-KEM-768 encapsulate -> HKDF-SHA3-256(salt=kemCt||ek, info=AAD) ->
// AES-256-GCM(iv, plaintext, AAD).
func (k tradeTestKey) encryptEnvelope(t *testing.T, plaintext []byte) tradeTestEnvelope {
	t.Helper()
	rawEk, err := base64.RawURLEncoding.DecodeString(k.pubEnc)
	if err != nil {
		t.Fatalf("decode pubEnc: %v", err)
	}
	ek, err := mlkem.NewEncapsulationKey768(rawEk)
	if err != nil {
		t.Fatalf("parse ek: %v", err)
	}
	shared, kemCt := ek.Encapsulate()
	salt := append(append([]byte{}, kemCt...), rawEk...)
	kek, err := hkdf.Key(sha3.New256, shared, salt, goldenEnvelopeAAD, 32)
	if err != nil {
		t.Fatalf("hkdf: %v", err)
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		t.Fatalf("aes: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("gcm: %v", err)
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		t.Fatalf("iv: %v", err)
	}
	ct := gcm.Seal(nil, iv, plaintext, []byte(goldenEnvelopeAAD))
	return tradeTestEnvelope{
		V:     2,
		Alg:   goldenEnvelopeAlg,
		KemCt: base64.RawURLEncoding.EncodeToString(kemCt),
		Iv:    base64.RawURLEncoding.EncodeToString(iv),
		Ct:    base64.RawURLEncoding.EncodeToString(ct),
	}
}

// decryptEnvelope is the recipient-side inverse used to prove the test helper
// envelope is a real ML-KEM + HKDF + AES-GCM roundtrip.
func (k tradeTestKey) decryptEnvelope(t *testing.T, env tradeTestEnvelope) []byte {
	t.Helper()
	kemCt, err := base64.RawURLEncoding.DecodeString(env.KemCt)
	if err != nil {
		t.Fatalf("decode kemCt: %v", err)
	}
	shared, err := k.encDK.Decapsulate(kemCt)
	if err != nil {
		t.Fatalf("decapsulate: %v", err)
	}
	rawEk := k.encDK.EncapsulationKey().Bytes()
	salt := append(append([]byte{}, kemCt...), rawEk...)
	kek, err := hkdf.Key(sha3.New256, shared, salt, goldenEnvelopeAAD, 32)
	if err != nil {
		t.Fatalf("hkdf: %v", err)
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		t.Fatalf("aes: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("gcm: %v", err)
	}
	iv, err := base64.RawURLEncoding.DecodeString(env.Iv)
	if err != nil {
		t.Fatalf("decode iv: %v", err)
	}
	ct, err := base64.RawURLEncoding.DecodeString(env.Ct)
	if err != nil {
		t.Fatalf("decode ct: %v", err)
	}
	plain, err := gcm.Open(nil, iv, ct, []byte(goldenEnvelopeAAD))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return plain
}

// asMap returns the envelope as a generic JSON object for mustJSON bodies.
func (e tradeTestEnvelope) asMap() map[string]any {
	return map[string]any{"v": e.V, "alg": e.Alg, "kemCt": e.KemCt, "iv": e.Iv, "ct": e.Ct}
}

// goldenTradeKey is the fixed-seed ML-KEM-768 + ML-DSA-65 key pair pinned to
// the golden constants above (cross-checked against @noble/post-quantum).
func goldenTradeKey(t *testing.T) tradeTestKey {
	t.Helper()
	key, err := tradeSeedKey(goldenKemSeedStart, goldenSigSeedStart)
	if err != nil {
		t.Fatalf("derive golden key: %v", err)
	}
	if key.pubEnc != goldenPubEnc || key.pubSign != goldenPubSign {
		t.Fatalf("golden key mismatch: pubEnc match=%v pubSign match=%v", key.pubEnc == goldenPubEnc, key.pubSign == goldenPubSign)
	}
	return key
}

func randomUUIDv7Style(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("uuid random: %v", err)
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:16])
}

func resetTradeTables(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	cleanup := func() {
		ctx := context.Background()
		for _, table := range []string{
			"event_log", "event_subscriptions", "trade_orders", "trade_products",
			"points_ledger", "trade_intents", "trade_account_keys",
		} {
			if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
				t.Errorf("reset %s: %v", table, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)
}

// tradeTestEnv builds a chat-capable env (OIDC provider for chat session login)
// plus an admin env (cookie session) and a fake Magpie service.
func tradeTestEnv(t *testing.T, pool *pgxpool.Pool, suffix string) (*testEnv, *testEnv, *fakeMagpieAdmin) {
	t.Helper()
	resetMagpieTables(t, pool)
	resetTradeTables(t, pool)
	env := magpieEnv(t, pool)
	adminEnv := magpieEnv(t, pool)
	chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	_, _ = chatSeedService(t, adminEnv, fake, "trade"+suffix)
	return env, adminEnv, fake
}

// tradeSeedBoundUser creates an account (kind=user), binds a Magpie key with
// the given balance on the fake gateway, and returns (accountID, chatToken).
func tradeSeedBoundUser(t *testing.T, env *testEnv, pool *pgxpool.Pool, fake *fakeMagpieAdmin, username string, balance int) (string, string) {
	t.Helper()
	// External chat users need an active chat authorization / chat.basic capability
	// after the account-domains gate (migration 0044 backfills real users; tests seed directly).
	id := seedExternalChatAccount(t, pool, accountSeed{Username: username, Password: "trade user password 123"})
	keyID := "mk-" + username
	cost := float64(balance) / 100
	if cost <= 0 {
		cost = 0.0001
	}
	if _, err := pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
SELECT $1::uuid, s.id, $2, $2, $3, '\x01', 'normal', $4 FROM magpie_services s LIMIT 1`,
		id, keyID, "sk-magpie-key-…"+keyID[len(keyID)-4:], balance); err != nil {
		t.Fatalf("seed magpie binding %s: %v", username, err)
	}
	fake.mu.Lock()
	fake.keys = append(fake.keys, fakeMagpieKey{
		ID: keyID, Name: keyID, Masked: "sk-magpie-key-…" + keyID[len(keyID)-4:],
		Off: balance <= 0, Limit: &fakeLimit{Period: "total", Cost: cost},
	})
	fake.mu.Unlock()
	token := chatLoginForAccount(t, env, id)
	return id, token
}

func tradeAuthHeaders(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func tradeRegisterKey(t *testing.T, env *testEnv, token string, key tradeTestKey) map[string]any {
	t.Helper()
	res := env.doAnon(t, http.MethodPost, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": key.pubEnc, "publicKeySign": key.pubSign,
	}), tradeAuthHeaders(token))
	if res.status != http.StatusCreated {
		t.Fatalf("register key status = %d (body %s)", res.status, res.body)
	}
	return decode(t, res.body)
}

func tradeCreateTransfer(t *testing.T, env *testEnv, token, toAccountID string, amount int, memo, idemKey string) httpResult {
	t.Helper()
	return env.doAnon(t, http.MethodPost, "/api/chat/trade/transfers", mustJSON(t, map[string]any{
		"toAccountId": toAccountID, "amountCents": amount, "memo": memo, "idempotencyKey": idemKey,
	}), tradeAuthHeaders(token))
}

func tradeFakeKey(t *testing.T, fake *fakeMagpieAdmin, keyID string) (fakeMagpieKey, bool) {
	t.Helper()
	for _, key := range fake.snapshot() {
		if key.ID == keyID {
			return key, true
		}
	}
	return fakeMagpieKey{}, false
}

func tradeBalance(t *testing.T, pool *pgxpool.Pool, accountID string) int {
	t.Helper()
	var balance int
	if err := pool.QueryRow(context.Background(),
		`SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, accountID).Scan(&balance); err != nil {
		t.Fatalf("read balance %s: %v", accountID, err)
	}
	return balance
}

// ---------------------------------------------------------------------------

// TestTradeGoldenVectors pins the post-quantum contract v2 golden vectors: the
// fixed-seed key matches golden pubEnc/pubSign, the fingerprint is
// base64url(sha3-256(kem||sign))[:16], the golden ML-DSA-65 signature verifies
// against the golden canonical (and a tampered signature fails), and a real
// ML-KEM-768 + HKDF-SHA3-256 + AES-256-GCM envelope roundtrips.
func TestTradeGoldenVectors(t *testing.T) {
	key := goldenTradeKey(t)

	// Fingerprint = base64url(sha3-256(pubEncBytes || pubSignBytes))[:16].
	encRaw, err := base64.RawURLEncoding.DecodeString(key.pubEnc)
	if err != nil {
		t.Fatalf("decode golden pubEnc: %v", err)
	}
	signRaw, err := base64.RawURLEncoding.DecodeString(key.pubSign)
	if err != nil {
		t.Fatalf("decode golden pubSign: %v", err)
	}
	if len(encRaw) != 1184 {
		t.Fatalf("golden pubEnc raw length = %d, want 1184", len(encRaw))
	}
	if len(signRaw) != 1952 {
		t.Fatalf("golden pubSign raw length = %d, want 1952", len(signRaw))
	}
	h := sha3.New256()
	h.Write(encRaw)
	h.Write(signRaw)
	if got := base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:16]); got != goldenFingerprint {
		t.Errorf("fingerprint = %s, want golden %s", got, goldenFingerprint)
	}

	// Golden ML-DSA-65 signature verifies against the golden canonical string.
	sig, err := base64.RawURLEncoding.DecodeString(goldenSignature)
	if err != nil {
		t.Fatalf("decode golden signature: %v", err)
	}
	if len(sig) != mldsa.MLDSA65SignatureSize {
		t.Fatalf("golden signature length = %d, want %d", len(sig), mldsa.MLDSA65SignatureSize)
	}
	if err := mldsa.Verify(key.signPriv.PublicKey(), []byte(goldenCanonical), sig, nil); err != nil {
		t.Fatalf("golden signature does not verify: %v", err)
	}
	// Flip one byte in the signature body: it must not verify.
	bad := append([]byte(nil), sig...)
	bad[len(bad)/2] ^= 0x01
	if err := mldsa.Verify(key.signPriv.PublicKey(), []byte(goldenCanonical), bad, nil); err == nil {
		t.Fatal("tampered golden signature still verified")
	}
	// The deterministic sign helper reproduces the golden signature bytes
	// (noble's extraEntropy:false path) and a random signature also verifies.
	if got := key.sign(t, goldenCanonical); got != goldenSignature {
		t.Errorf("deterministic sign = %s, want golden", got)
	}
	randSig, err := key.signPriv.Sign(nil, []byte(goldenCanonical), nil)
	if err != nil {
		t.Fatalf("random sign: %v", err)
	}
	if err := mldsa.Verify(key.signPriv.PublicKey(), []byte(goldenCanonical), randSig, nil); err != nil {
		t.Fatalf("randomized ML-DSA-65 signature does not verify: %v", err)
	}

	// Real v2 envelope roundtrip: kemCt is a 1088-byte ML-KEM-768 ciphertext,
	// iv 12 bytes, ct carries the 16-byte GCM tag, and decapsulation recovers
	// the plaintext.
	envelope := key.encryptEnvelope(t, []byte("hello post-quantum world"))
	if kemCt, err := base64.RawURLEncoding.DecodeString(envelope.KemCt); err != nil || len(kemCt) != 1088 {
		t.Fatalf("envelope kemCt invalid: len=%d err=%v", len(kemCt), err)
	}
	if iv, err := base64.RawURLEncoding.DecodeString(envelope.Iv); err != nil || len(iv) != 12 {
		t.Fatalf("envelope iv invalid: len=%d err=%v", len(iv), err)
	}
	if ct, err := base64.RawURLEncoding.DecodeString(envelope.Ct); err != nil || len(ct) < 17 {
		t.Fatalf("envelope ct invalid: len=%d err=%v", len(ct), err)
	}
	if plain := key.decryptEnvelope(t, envelope); string(plain) != "hello post-quantum world" {
		t.Fatalf("envelope roundtrip = %q", plain)
	}
}

// TestTradeKeyRegistrationLookup covers POST/PUT /api/chat/trade/key, /me and
// /lookup: idempotency, conflicts, validation details, rotation signatures,
// lookup ordering/privacy and tradeReady.
func TestTradeKeyRegistrationLookup(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	env, _, fake := tradeTestEnv(t, pool, suffix)
	_ = fake

	username := "keyu" + suffix
	userID, token := tradeSeedBoundUser(t, env, pool, fake, username, 0)
	headers := tradeAuthHeaders(token)

	// No bearer -> 401 on every trade endpoint.
	if res := env.doAnon(t, http.MethodGet, "/api/chat/trade/me", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous me status = %d, want 401", res.status)
	}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": "x", "publicKeySign": "y",
	}), nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous key register status = %d, want 401 (body %s)", res.status, res.body)
	}

	// Before registration: keyRegistered=false, points from magpie binding.
	me := env.doAnon(t, http.MethodGet, "/api/chat/trade/me", "", headers)
	if me.status != http.StatusOK {
		t.Fatalf("me status = %d (body %s)", me.status, me.body)
	}
	meBody := decode(t, me.body)
	account := meBody["account"].(map[string]any)
	if account["id"] != userID || account["username"] != username {
		t.Errorf("me account = %v", account)
	}
	points := meBody["points"].(map[string]any)
	if points["balanceCents"] != float64(0) || points["groupKey"] != "normal" || points["groupName"] != "普通组" || points["concurrency"] != float64(4) {
		t.Errorf("me points = %v", points)
	}
	trade := meBody["trade"].(map[string]any)
	if trade["keyRegistered"] != false || trade["keyFingerprint"] != nil || trade["publicKeyEnc"] != nil || trade["publicKeySign"] != nil {
		t.Errorf("me trade before registration = %v", trade)
	}

	// Invalid keys: wrong length / malformed polynomials / tampered sign key.
	badKem := newTradeTestKey(t)
	badKemRaw, _ := base64.RawURLEncoding.DecodeString(badKem.pubEnc)
	badKemRaw[0] = 0xff
	badKemRaw[1] = 0xff // first 12-bit coefficient > q-1
	zeroKem := append([]byte{0x01}, make([]byte, 1183)...)
	for _, tc := range []struct {
		name string
		enc  string
		sign string
	}{
		{"short", "AAAA", "AAAA"},
		{"kem-wrong-length", base64.RawURLEncoding.EncodeToString(make([]byte, 65)), newTradeTestKey(t).pubSign},
		{"kem-bad-polynomial", base64.RawURLEncoding.EncodeToString(badKemRaw), newTradeTestKey(t).pubSign},
		{"sign-wrong-length", newTradeTestKey(t).pubEnc, base64.RawURLEncoding.EncodeToString(make([]byte, 65))},
		{"sign-not-1952", newTradeTestKey(t).pubEnc, base64.RawURLEncoding.EncodeToString(zeroKem)},
	} {
		res := env.doAnon(t, http.MethodPost, "/api/chat/trade/key", mustJSON(t, map[string]any{
			"publicKeyEnc": tc.enc, "publicKeySign": tc.sign,
		}), headers)
		if res.status != http.StatusBadRequest {
			t.Errorf("%s key status = %d, want 400 (body %s)", tc.name, res.status, res.body)
			continue
		}
		body := decode(t, res.body)
		assertErrorCode(t, body, "E_VALIDATION")
		tech, _ := body["technical"].(map[string]any)
		details, _ := tech["details"].([]any)
		if len(details) == 0 {
			t.Errorf("%s validation error has no technical.details: %s", tc.name, res.body)
		}
	}

	// Lookup before key: tradeReady=false.
	look := env.doAnon(t, http.MethodGet, "/api/chat/trade/lookup?q="+url.QueryEscape(username), "", headers)
	if look.status != http.StatusOK {
		t.Fatalf("lookup status = %d (body %s)", look.status, look.body)
	}
	lookBody := decode(t, look.body)
	items := lookBody["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["tradeReady"] != false {
		t.Fatalf("lookup before key = %v", lookBody)
	}
	// Lookup must never expose points.
	if _, has := items[0].(map[string]any)["balanceCents"]; has {
		t.Errorf("lookup exposed balanceCents: %v", items[0])
	}

	// First registration: golden keys -> 201 created=true with golden fingerprint.
	golden := goldenTradeKey(t)
	first := env.doAnon(t, http.MethodPost, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": golden.pubEnc, "publicKeySign": golden.pubSign,
	}), headers)
	if first.status != http.StatusCreated {
		t.Fatalf("first key status = %d (body %s)", first.status, first.body)
	}
	firstBody := decode(t, first.body)
	if firstBody["keyRegistered"] != true || firstBody["created"] != true || firstBody["keyFingerprint"] != goldenFingerprint {
		t.Errorf("first key body = %v", firstBody)
	}

	// Idempotent identical registration: 200 created=false.
	idem := env.doAnon(t, http.MethodPost, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": golden.pubEnc, "publicKeySign": golden.pubSign,
	}), headers)
	if idem.status != http.StatusOK {
		t.Fatalf("idempotent key status = %d (body %s)", idem.status, idem.body)
	}
	if body := decode(t, idem.body); body["created"] != false || body["keyFingerprint"] != goldenFingerprint {
		t.Errorf("idempotent key body = %v", body)
	}

	// Padded base64url (with "=") is rejected: contract uses unpadded b64u only.
	paddedEnc := golden.pubEnc + "="
	paddedRes := env.doAnon(t, http.MethodPost, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": paddedEnc, "publicKeySign": golden.pubSign,
	}), tradeAuthHeaders(token))
	if paddedRes.status != http.StatusBadRequest {
		t.Fatalf("padded key status = %d, want 400 (body %s)", paddedRes.status, paddedRes.body)
	}
	assertErrorCode(t, decode(t, paddedRes.body), "E_VALIDATION")
	if n := countRows(t, pool, `SELECT count(*) FROM trade_account_keys WHERE account_id = $1::uuid`, userID); n != 1 {
		t.Errorf("padded key attempt changed stored keys (%d rows), want 1", n)
	}

	// Different keys on existing registration: 409 E_TRADE_KEY_EXISTS.
	other := newTradeTestKey(t)
	conflict := env.doAnon(t, http.MethodPost, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": other.pubEnc, "publicKeySign": other.pubSign,
	}), headers)
	if conflict.status != http.StatusConflict {
		t.Fatalf("conflict key status = %d (body %s)", conflict.status, conflict.body)
	}
	assertErrorCode(t, decode(t, conflict.body), "E_TRADE_KEY_EXISTS")

	// Lookup after key: tradeReady=true with fingerprint and pubkey, no points.
	look = env.doAnon(t, http.MethodGet, "/api/chat/trade/lookup?q="+url.QueryEscape(username), "", headers)
	items = decode(t, look.body)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("lookup after key items = %v", items)
	}
	item := items[0].(map[string]any)
	if item["tradeReady"] != true || item["keyFingerprint"] != goldenFingerprint || item["publicKeyEnc"] != golden.pubEnc {
		t.Errorf("lookup after key item = %v", item)
	}
	if _, has := item["balanceCents"]; has {
		t.Errorf("lookup after key exposed balance: %v", item)
	}
	// Lookup by account id prefix and empty q validation.
	byID := env.doAnon(t, http.MethodGet, "/api/chat/trade/lookup?q="+url.QueryEscape(userID[:8]), "", headers)
	if byID.status != http.StatusOK || len(decode(t, byID.body)["items"].([]any)) != 1 {
		t.Errorf("lookup by id prefix = %d %s", byID.status, byID.body)
	}
	if res := env.doAnon(t, http.MethodGet, "/api/chat/trade/lookup?q=", "", headers); res.status != http.StatusBadRequest {
		t.Errorf("empty lookup q status = %d, want 400", res.status)
	}

	// Rotation: another account with no key -> 409 E_TRADE_KEY_NOT_SET.
	noKeyID, noKeyToken := tradeSeedBoundUser(t, env, pool, fake, "nokey"+suffix, 0)
	_ = noKeyID
	rotRes := env.doAnon(t, http.MethodPut, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": other.pubEnc, "publicKeySign": other.pubSign, "previousSignature": "x",
	}), tradeAuthHeaders(noKeyToken))
	if rotRes.status != http.StatusConflict {
		t.Fatalf("rotate without key status = %d (body %s)", rotRes.status, rotRes.body)
	}
	assertErrorCode(t, decode(t, rotRes.body), "E_TRADE_KEY_NOT_SET")
	// State check wins over payload validation: no key + malformed new key ->
	// 409 E_TRADE_KEY_NOT_SET (not 400 E_VALIDATION).
	rotInvalid := env.doAnon(t, http.MethodPut, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": "not-a-point", "publicKeySign": "not-a-point", "previousSignature": "x",
	}), tradeAuthHeaders(noKeyToken))
	if rotInvalid.status != http.StatusConflict {
		t.Fatalf("rotate without key + invalid key status = %d, want 409 (body %s)", rotInvalid.status, rotInvalid.body)
	}
	assertErrorCode(t, decode(t, rotInvalid.body), "E_TRADE_KEY_NOT_SET")

	// Rotation with wrong previousSignature -> 401 E_TRADE_SIGNATURE_INVALID.
	badRotate := env.doAnon(t, http.MethodPut, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": other.pubEnc, "publicKeySign": other.pubSign, "previousSignature": "AAAA",
	}), headers)
	if badRotate.status != http.StatusUnauthorized {
		t.Fatalf("rotate bad signature status = %d (body %s)", badRotate.status, badRotate.body)
	}
	assertErrorCode(t, decode(t, badRotate.body), "E_TRADE_SIGNATURE_INVALID")

	// Rotation with the golden private key over the rotate canonical string.
	rotateCanonical := "fde2e-trade-rotate-v2\n" + userID + "\n" + other.pubEnc + "\n" + other.pubSign
	rotated := env.doAnon(t, http.MethodPut, "/api/chat/trade/key", mustJSON(t, map[string]any{
		"publicKeyEnc": other.pubEnc, "publicKeySign": other.pubSign,
		"previousSignature": golden.sign(t, rotateCanonical),
	}), headers)
	if rotated.status != http.StatusOK {
		t.Fatalf("rotate status = %d (body %s)", rotated.status, rotated.body)
	}
	rotBody := decode(t, rotated.body)
	if rotBody["created"] != false || rotBody["publicKeyEnc"] != other.pubEnc || rotBody["publicKeySign"] != other.pubSign {
		t.Errorf("rotate body = %v", rotBody)
	}
	if rotBody["keyFingerprint"] == goldenFingerprint || rotBody["keyFingerprint"] == "" {
		t.Errorf("rotate fingerprint = %v, want new non-empty", rotBody["keyFingerprint"])
	}
	// Me reflects the rotated key.
	me = env.doAnon(t, http.MethodGet, "/api/chat/trade/me", "", headers)
	if tradeMap := decode(t, me.body)["trade"].(map[string]any); tradeMap["keyRegistered"] != true || tradeMap["publicKeyEnc"] != other.pubEnc {
		t.Errorf("me after rotate = %v", tradeMap)
	}
}

// TestTradeTransferConfirmSettlement covers creation validation, unique pending,
// cancel, real confirm with a golden-derived signing key, atomic settlement,
// ledger rows, Magpie sync (limit + off/on), rollback-free happy path, repeat
// confirm conflict, expiry, cap exceeded, and concurrent confirm single winner.
func TestTradeTransferConfirmSettlement(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	env, _, fake := tradeTestEnv(t, pool, suffix)
	goldenKey := goldenTradeKey(t)

	userA := "trda" + suffix
	userB := "trdb" + suffix
	userC := "trdc" + suffix
	idA, tokenA := tradeSeedBoundUser(t, env, pool, fake, userA, 500)
	idB, tokenB := tradeSeedBoundUser(t, env, pool, fake, userB, 0)
	idC, tokenC := tradeSeedBoundUser(t, env, pool, fake, userC, 0)
	tradeRegisterKey(t, env, tokenA, goldenKey)
	keyB := newTradeTestKey(t)
	tradeRegisterKey(t, env, tokenB, keyB)

	// Validation failures keep nothing pending.
	checkErr := func(name string, res httpResult, wantStatus int, wantCode string) {
		t.Helper()
		if res.status != wantStatus {
			t.Errorf("%s status = %d, want %d (body %s)", name, res.status, wantStatus, res.body)
			return
		}
		if wantCode != "" {
			assertErrorCode(t, decode(t, res.body), wantCode)
		}
	}
	checkErr("self transfer", tradeCreateTransfer(t, env, tokenA, idA, 10, "", "self-"+suffix), http.StatusBadRequest, "E_VALIDATION")
	checkErr("zero amount", tradeCreateTransfer(t, env, tokenA, idB, 0, "", "zero-"+suffix), http.StatusBadRequest, "E_VALIDATION")
	checkErr("over cap amount", tradeCreateTransfer(t, env, tokenA, idB, 100000001, "", "cap-"+suffix), http.StatusBadRequest, "E_VALIDATION")
	checkErr("unknown recipient", tradeCreateTransfer(t, env, tokenA, "11111111-2222-3333-4444-555555555555", 10, "", "unk-"+suffix), http.StatusBadRequest, "E_VALIDATION")
	checkErr("recipient no key", tradeCreateTransfer(t, env, tokenA, idC, 10, "", "nc-"+suffix), http.StatusBadRequest, "E_VALIDATION")
	checkErr("insufficient points", tradeCreateTransfer(t, env, tokenA, idB, 501, "", "ins-"+suffix), http.StatusBadRequest, "E_INSUFFICIENT_POINTS")
	checkErr("sender no key", tradeCreateTransfer(t, env, tokenC, idB, 1, "", "nok-"+suffix), http.StatusConflict, "E_TRADE_KEY_NOT_SET")
	if n := countRows(t, pool, `SELECT count(*) FROM trade_intents`); n != 0 {
		t.Fatalf("validation failures created %d intents, want 0", n)
	}

	// Create a pending transfer (amount 120): idempotency + unique pending.
	created := tradeCreateTransfer(t, env, tokenA, idB, 120, "lunch", "t1-"+suffix)
	if created.status != http.StatusCreated {
		t.Fatalf("create transfer status = %d (body %s)", created.status, created.body)
	}
	createdBody := decode(t, created.body)
	intent := createdBody["intent"].(map[string]any)
	intentID := intent["id"].(string)
	canonical := intent["canonicalString"].(string)
	nonce := intent["confirmNonce"].(string)
	if intent["status"] != "pending" || intent["kind"] != "transfer" || intent["amountCents"] != float64(120) || intent["memo"] != "lunch" {
		t.Errorf("created intent = %v", intent)
	}
	if len(nonce) < 16 || !strings.HasPrefix(canonical, "fde2e-trade-confirm-v2\n"+intentID+"\ntransfer\n"+idA+"\n"+idB+"\n120\n"+nonce) {
		t.Errorf("canonical = %q (nonce=%d chars)", canonical, len(nonce))
	}
	if intent["expiresAt"] == nil || intent["createdAt"] == nil {
		t.Errorf("intent timestamps missing = %v", intent)
	}
	cp := createdBody["counterparty"].(map[string]any)
	if cp["accountId"] != idB || cp["username"] != userB || cp["publicKeyEnc"] != keyB.pubEnc || cp["publicKeySign"] != keyB.pubSign || cp["keyFingerprint"] == "" {
		t.Errorf("counterparty = %v", cp)
	}

	// Same idempotencyKey returns the same intent (no new row).
	again := tradeCreateTransfer(t, env, tokenA, idB, 120, "lunch", "t1-"+suffix)
	if again.status != http.StatusOK && again.status != http.StatusCreated {
		t.Fatalf("idempotent transfer status = %d (body %s)", again.status, again.body)
	}
	if got := decode(t, again.body)["intent"].(map[string]any)["id"]; got != intentID {
		t.Errorf("idempotent intent id = %v, want %s", got, intentID)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM trade_intents WHERE from_account_id = $1::uuid`, idA); n != 1 {
		t.Errorf("idempotent create left %d intents, want 1", n)
	}

	// Second pending (different key): 409 E_TRADE_ACTIVE_PENDING with existingIntentId.
	second := tradeCreateTransfer(t, env, tokenA, idB, 10, "", "t2-"+suffix)
	if second.status != http.StatusConflict {
		t.Fatalf("second pending status = %d (body %s)", second.status, second.body)
	}
	secondBody := decode(t, second.body)
	assertErrorCode(t, secondBody, "E_TRADE_ACTIVE_PENDING")
	details, _ := secondBody["details"].(map[string]any)
	if details["existingIntentId"] != intentID {
		t.Errorf("details.existingIntentId = %v, want %s (body %s)", details["existingIntentId"], intentID, second.body)
	}
	if existingIntent, _ := details["existingIntent"].(map[string]any); existingIntent["id"] != intentID {
		t.Errorf("details.existingIntent = %v", details["existingIntent"])
	}

	// Non-participant cannot read the intent; list/get projections omit nonce.
	if res := env.doAnon(t, http.MethodGet, "/api/chat/trade/intents/"+intentID, "", tradeAuthHeaders(tokenB)); res.status != http.StatusOK {
		t.Errorf("recipient get intent status = %d", res.status)
	} else if _, has := decode(t, res.body)["intent"].(map[string]any)["confirmNonce"]; has {
		t.Error("intent get projection exposed confirmNonce")
	}
	if res := env.doAnon(t, http.MethodGet, "/api/chat/trade/intents/"+intentID, "", tradeAuthHeaders(tokenC)); res.status != http.StatusNotFound {
		t.Errorf("outsider get intent status = %d, want 404", res.status)
	}
	// Non-sender cancel -> 404; sender cancel works; re-cancel -> 409.
	if res := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intentID+"/cancel", `{}`, tradeAuthHeaders(tokenB)); res.status != http.StatusNotFound {
		t.Errorf("recipient cancel status = %d, want 404", res.status)
	}
	cancel := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intentID+"/cancel", `{}`, tradeAuthHeaders(tokenA))
	if cancel.status != http.StatusOK {
		t.Fatalf("cancel status = %d (body %s)", cancel.status, cancel.body)
	}
	cancelBody := decode(t, cancel.body)
	if cancelIntent := cancelBody["intent"].(map[string]any); cancelIntent["status"] != "cancelled" || cancelIntent["cancelledAt"] == nil {
		t.Errorf("cancel intent = %v", cancelIntent)
	}
	reCancel := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intentID+"/cancel", `{}`, tradeAuthHeaders(tokenA))
	if reCancel.status != http.StatusConflict {
		t.Errorf("re-cancel status = %d, want 409", reCancel.status)
	}

	// Fresh transfer for settlement: amount 120 from A (500) to B (0).
	created = tradeCreateTransfer(t, env, tokenA, idB, 120, "settle", "t3-"+suffix)
	if created.status != http.StatusCreated {
		t.Fatalf("settle create status = %d (body %s)", created.status, created.body)
	}
	createdBody = decode(t, created.body)
	intent = createdBody["intent"].(map[string]any)
	intentID = intent["id"].(string)
	canonical = intent["canonicalString"].(string)
	nonce = intent["confirmNonce"].(string)

	// Tampered signature -> 401 E_TRADE_SIGNATURE_INVALID, points unchanged.
	goodSig := goldenKey.sign(t, canonical)
	// Tamper one DER byte (flip midway through the signature scalar) so the
	// change is in significant bits, not base64 padding bits.
	rawSig, err := base64.RawURLEncoding.DecodeString(goodSig)
	if err != nil {
		t.Fatalf("decode goodSig: %v", err)
	}
	rawSig[len(rawSig)/2] ^= 0x01
	tampered := base64.RawURLEncoding.EncodeToString(rawSig)
	badConfirm := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intentID+"/confirm", mustJSON(t, map[string]any{
		"signature": tampered,
	}), tradeAuthHeaders(tokenA))
	if badConfirm.status != http.StatusUnauthorized {
		t.Fatalf("tampered confirm status = %d (body %s)", badConfirm.status, badConfirm.body)
	}
	assertErrorCode(t, decode(t, badConfirm.body), "E_TRADE_SIGNATURE_INVALID")
	if got := tradeBalance(t, pool, idA); got != 500 {
		t.Fatalf("balance A after failed confirm = %d, want 500", got)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM trade_intents WHERE id = $1::uuid AND status = 'pending'`, intentID); n != 1 {
		t.Fatalf("failed confirm changed intent state (pending rows=%d)", n)
	}
	// Missing signature -> 401 E_TRADE_SIGNATURE_INVALID (before any state change).
	noSig := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intentID+"/confirm", `{}`, tradeAuthHeaders(tokenA))
	if noSig.status != http.StatusUnauthorized {
		t.Fatalf("confirm without signature status = %d, want 401 (body %s)", noSig.status, noSig.body)
	}
	assertErrorCode(t, decode(t, noSig.body), "E_TRADE_SIGNATURE_INVALID")
	if got := tradeBalance(t, pool, idA); got != 500 {
		t.Fatalf("balance A after missing-signature confirm = %d, want 500", got)
	}
	// Outsider cannot confirm (404), recipient cannot confirm (404).
	if res := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intentID+"/confirm", mustJSON(t, map[string]any{"signature": goodSig}), tradeAuthHeaders(tokenC)); res.status != http.StatusNotFound {
		t.Errorf("outsider confirm status = %d, want 404", res.status)
	}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intentID+"/confirm", mustJSON(t, map[string]any{"signature": goodSig}), tradeAuthHeaders(tokenB)); res.status != http.StatusNotFound {
		t.Errorf("recipient confirm status = %d, want 404 (body %s)", res.status, res.body)
	}

	// Valid confirm: 200 completed, balances/ledger/Magpie synced, audit written.
	confirm := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intentID+"/confirm", mustJSON(t, map[string]any{
		"signature": goodSig,
	}), tradeAuthHeaders(tokenA))
	if confirm.status != http.StatusOK {
		t.Fatalf("confirm status = %d (body %s)", confirm.status, confirm.body)
	}
	confirmBody := decode(t, confirm.body)
	confirmedIntent := confirmBody["intent"].(map[string]any)
	if confirmedIntent["status"] != "completed" || confirmedIntent["completedAt"] == nil {
		t.Errorf("confirmed intent = %v", confirmedIntent)
	}
	points := confirmBody["points"].(map[string]any)
	if points["balanceCents"] != float64(380) {
		t.Errorf("confirm points = %v, want 380", points)
	}
	ledger := confirmBody["ledger"].([]any)
	if len(ledger) != 1 {
		t.Fatalf("confirm ledger = %v, want 1 sender row", ledger)
	}
	senderRow := ledger[0].(map[string]any)
	if senderRow["deltaCents"] != float64(-120) || senderRow["balanceAfterCents"] != float64(380) ||
		senderRow["counterpartyAccountId"] != idB || senderRow["counterpartyUsername"] != userB ||
		senderRow["reason"] != "transfer" || senderRow["refId"] != intentID {
		t.Errorf("sender ledger row = %v", senderRow)
	}
	if confirmBody["order"] != nil {
		t.Errorf("transfer confirm order = %v, want null", confirmBody["order"])
	}
	if got := tradeBalance(t, pool, idA); got != 380 {
		t.Errorf("DB balance A = %d, want 380", got)
	}
	if got := tradeBalance(t, pool, idB); got != 120 {
		t.Errorf("DB balance B = %d, want 120", got)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM points_ledger WHERE ref_id = $1`, intentID); n != 2 {
		t.Errorf("points_ledger rows = %d, want 2", n)
	}
	var recipientDelta, recipientAfter int
	if err := pool.QueryRow(context.Background(),
		`SELECT delta_cents, balance_after_cents FROM points_ledger WHERE account_id = $1::uuid AND ref_id = $2`, idB, intentID,
	).Scan(&recipientDelta, &recipientAfter); err != nil {
		t.Fatalf("read recipient ledger: %v", err)
	}
	if recipientDelta != 120 || recipientAfter != 120 {
		t.Errorf("recipient ledger = (%d, %d), want (120, 120)", recipientDelta, recipientAfter)
	}

	// Magpie gateway sync: from 380 cents -> 3.80 on-key; to 120 -> 1.20 on-key.
	fakeKeyA, ok := tradeFakeKey(t, fake, "mk-"+userA)
	if !ok {
		t.Fatalf("fake key A missing")
	}
	if fakeKeyA.Limit == nil || fakeKeyA.Limit.Cost != 3.8 || fakeKeyA.Off {
		t.Errorf("fake key A after confirm = %+v, want cost 3.80 off=false", fakeKeyA)
	}
	fakeKeyB, ok := tradeFakeKey(t, fake, "mk-"+userB)
	if !ok {
		t.Fatalf("fake key B missing")
	}
	if fakeKeyB.Limit == nil || fakeKeyB.Limit.Cost != 1.2 || fakeKeyB.Off {
		t.Errorf("fake key B after confirm = %+v, want cost 1.20 off=false", fakeKeyB)
	}

	// Audit trade.intent.confirm exists and does not contain signature/nonce.
	var auditMeta string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta::text FROM audit_events WHERE event_type = 'trade.intent.confirm' AND account_id = $1::uuid ORDER BY id DESC LIMIT 1`, idA,
	).Scan(&auditMeta); err != nil {
		t.Fatalf("read confirm audit: %v", err)
	}
	if strings.Contains(auditMeta, goodSig) || strings.Contains(auditMeta, nonce) {
		t.Errorf("confirm audit leaked signature/nonce: %s", auditMeta)
	}
	if !strings.Contains(auditMeta, `"intentId"`) || !strings.Contains(auditMeta, `"signatureLen"`) {
		t.Errorf("confirm audit meta = %s", auditMeta)
	}

	// Repeat confirm: 409, no double deduction.
	repeat := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intentID+"/confirm", mustJSON(t, map[string]any{
		"signature": goodSig,
	}), tradeAuthHeaders(tokenA))
	if repeat.status != http.StatusConflict {
		t.Fatalf("repeat confirm status = %d (body %s)", repeat.status, repeat.body)
	}
	assertErrorCode(t, decode(t, repeat.body), "E_TRADE_INVALID_STATE")
	if got := tradeBalance(t, pool, idA); got != 380 {
		t.Errorf("balance A after repeat confirm = %d, want 380", got)
	}
	if got := tradeBalance(t, pool, idB); got != 120 {
		t.Errorf("balance B after repeat confirm = %d, want 120", got)
	}

	// Ledger endpoint returns the two rows for A (desc); B sees only B's.
	ledgerRes := env.doAnon(t, http.MethodGet, "/api/chat/trade/ledger", "", tradeAuthHeaders(tokenA))
	if ledgerRes.status != http.StatusOK {
		t.Fatalf("ledger status = %d (body %s)", ledgerRes.status, ledgerRes.body)
	}
	ledgerBody := decode(t, ledgerRes.body)
	if ledgerBody["total"] != float64(1) {
		t.Errorf("ledger total A = %v, want 1", ledgerBody["total"])
	}
	if items := ledgerBody["items"].([]any); len(items) != 1 || items[0].(map[string]any)["refId"] != intentID {
		t.Errorf("ledger items A = %v", ledgerBody["items"])
	}
	// Intents list filtering + participant visibility.
	listB := env.doAnon(t, http.MethodGet, "/api/chat/trade/intents?status=completed", "", tradeAuthHeaders(tokenB))
	if listB.status != http.StatusOK {
		t.Fatalf("intents list B status = %d", listB.status)
	}
	listBBody := decode(t, listB.body)
	if listBBody["total"] != float64(1) {
		t.Errorf("intents list B total = %v, want 1", listBBody["total"])
	}
	itemsB := listBBody["items"].([]any)
	if len(itemsB) != 1 {
		t.Fatalf("intents list B items = %v", itemsB)
	}
	itemB := itemsB[0].(map[string]any)
	if itemB["status"] != "completed" || itemB["confirmNonce"] != nil || itemB["canonicalString"] != nil {
		t.Errorf("intents list item = %v", itemB)
	}
	listC := env.doAnon(t, http.MethodGet, "/api/chat/trade/intents", "", tradeAuthHeaders(tokenC))
	if total := decode(t, listC.body)["total"]; total != float64(0) {
		t.Errorf("outsider intents total = %v, want 0", total)
	}

	// Drain A to zero (380 -> 0): sender key goes off, recipient stays on.
	drain := tradeCreateTransfer(t, env, tokenA, idB, 380, "", "t4-"+suffix)
	if drain.status != http.StatusCreated {
		t.Fatalf("drain create status = %d (body %s)", drain.status, drain.body)
	}
	drainIntent := decode(t, drain.body)["intent"].(map[string]any)
	drainID := drainIntent["id"].(string)
	drainSig := goldenKey.sign(t, drainIntent["canonicalString"].(string))
	drainConfirm := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+drainID+"/confirm", mustJSON(t, map[string]any{
		"signature": drainSig,
	}), tradeAuthHeaders(tokenA))
	if drainConfirm.status != http.StatusOK {
		t.Fatalf("drain confirm status = %d (body %s)", drainConfirm.status, drainConfirm.body)
	}
	if points := decode(t, drainConfirm.body)["points"].(map[string]any); points["balanceCents"] != float64(0) {
		t.Errorf("drain points = %v, want 0", points)
	}
	if got := tradeBalance(t, pool, idA); got != 0 {
		t.Errorf("balance A after drain = %d, want 0", got)
	}
	if got := tradeBalance(t, pool, idB); got != 500 {
		t.Errorf("balance B after drain = %d, want 500", got)
	}
	fakeKeyA, _ = tradeFakeKey(t, fake, "mk-"+userA)
	if !fakeKeyA.Off {
		t.Errorf("fake key A after zero balance = %+v, want off=true", fakeKeyA)
	}
	if fakeKeyA.Limit == nil || fakeKeyA.Limit.Cost != 0.0001 {
		t.Errorf("fake key A zero limit = %+v, want 0.0001", fakeKeyA.Limit)
	}
	fakeKeyB, _ = tradeFakeKey(t, fake, "mk-"+userB)
	if fakeKeyB.Off || fakeKeyB.Limit.Cost != 5.0 {
		t.Errorf("fake key B after drain = %+v, want cost 5.00 off=false", fakeKeyB)
	}

	// B (500) transfers to A (0): B goes on-key again, A becomes on-key (>0).
	reOn := tradeCreateTransfer(t, env, tokenB, idA, 50, "", "t5-"+suffix)
	if reOn.status != http.StatusCreated {
		t.Fatalf("re-on create status = %d (body %s)", reOn.status, reOn.body)
	}
	reOnIntent := decode(t, reOn.body)["intent"].(map[string]any)
	reOnSig := keyB.sign(t, reOnIntent["canonicalString"].(string))
	reOnConfirm := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+reOnIntent["id"].(string)+"/confirm", mustJSON(t, map[string]any{
		"signature": reOnSig,
	}), tradeAuthHeaders(tokenB))
	if reOnConfirm.status != http.StatusOK {
		t.Fatalf("re-on confirm status = %d (body %s)", reOnConfirm.status, reOnConfirm.body)
	}
	fakeKeyA, _ = tradeFakeKey(t, fake, "mk-"+userA)
	if fakeKeyA.Off || fakeKeyA.Limit.Cost != 0.5 {
		t.Errorf("fake key A after receiving = %+v, want cost 0.50 off=false", fakeKeyA)
	}
	fakeKeyB, _ = tradeFakeKey(t, fake, "mk-"+userB)
	if fakeKeyB.Off || fakeKeyB.Limit.Cost != 4.5 {
		t.Errorf("fake key B after sending = %+v, want cost 4.50 off=false", fakeKeyB)
	}

	// Expired intent: confirm -> 409 E_TRADE_INTENT_EXPIRED, status expired,
	// and the partial unique index allows a fresh pending intent afterwards.
	expiredRes := tradeCreateTransfer(t, env, tokenA, idB, 10, "", "t6-"+suffix)
	if expiredRes.status != http.StatusCreated {
		t.Fatalf("expire fixture status = %d (body %s)", expiredRes.status, expiredRes.body)
	}
	expiredIntent := decode(t, expiredRes.body)["intent"].(map[string]any)
	expiredID := expiredIntent["id"].(string)
	expiredSig := goldenKey.sign(t, expiredIntent["canonicalString"].(string))
	if _, err := pool.Exec(context.Background(), `UPDATE trade_intents SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, expiredID); err != nil {
		t.Fatalf("force expire intent: %v", err)
	}
	expiredConfirm := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+expiredID+"/confirm", mustJSON(t, map[string]any{
		"signature": expiredSig,
	}), tradeAuthHeaders(tokenA))
	if expiredConfirm.status != http.StatusConflict {
		t.Fatalf("expired confirm status = %d (body %s)", expiredConfirm.status, expiredConfirm.body)
	}
	assertErrorCode(t, decode(t, expiredConfirm.body), "E_TRADE_INTENT_EXPIRED")
	if n := countRows(t, pool, `SELECT count(*) FROM trade_intents WHERE id = $1::uuid AND status = 'expired'`, expiredID); n != 1 {
		t.Errorf("expired intent status not marked expired")
	}
	if got := tradeBalance(t, pool, idA); got != 50 {
		t.Errorf("balance A after expired confirm = %d, want 50", got)
	}
	if res := tradeCreateTransfer(t, env, tokenA, idB, 10, "", "t7-"+suffix); res.status != http.StatusCreated {
		t.Errorf("create after expiry status = %d (body %s), partial unique index should allow new pending", res.status, res.body)
	}

	// Points cap exceeded: B raised near cap, A (50) tries to push 20 over.
	if _, err := pool.Exec(context.Background(), `UPDATE magpie_user_keys SET balance_cents = 99999990 WHERE account_id = $1::uuid`, idB); err != nil {
		t.Fatalf("raise B balance near cap: %v", err)
	}
	// Cancel the pending from t7 first.
	var pendingID string
	if err := pool.QueryRow(context.Background(), `SELECT id::text FROM trade_intents WHERE from_account_id = $1::uuid AND status = 'pending'`, idA).Scan(&pendingID); err != nil {
		t.Fatalf("load pending intent: %v", err)
	}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+pendingID+"/cancel", `{}`, tradeAuthHeaders(tokenA)); res.status != http.StatusOK {
		t.Fatalf("cancel pending status = %d (body %s)", res.status, res.body)
	}
	capCreate := tradeCreateTransfer(t, env, tokenA, idB, 20, "", "t8-"+suffix)
	if capCreate.status != http.StatusCreated {
		t.Fatalf("cap create status = %d (body %s)", capCreate.status, capCreate.body)
	}
	capIntent := decode(t, capCreate.body)["intent"].(map[string]any)
	capSig := goldenKey.sign(t, capIntent["canonicalString"].(string))
	capConfirm := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+capIntent["id"].(string)+"/confirm", mustJSON(t, map[string]any{
		"signature": capSig,
	}), tradeAuthHeaders(tokenA))
	if capConfirm.status != http.StatusConflict {
		t.Fatalf("cap confirm status = %d (body %s)", capConfirm.status, capConfirm.body)
	}
	assertErrorCode(t, decode(t, capConfirm.body), "E_POINTS_CAP_EXCEEDED")
	if got := tradeBalance(t, pool, idA); got != 50 {
		t.Errorf("balance A after cap exceed = %d, want 50", got)
	}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+capIntent["id"].(string)+"/cancel", `{}`, tradeAuthHeaders(tokenA)); res.status != http.StatusOK {
		t.Errorf("cancel after cap exceed status = %d, want 200", res.status)
	}

	// Concurrent confirm: exactly one succeeds (200), the other conflicts (409).
	if _, err := pool.Exec(context.Background(), `UPDATE magpie_user_keys SET balance_cents = 99999990 WHERE account_id = $1::uuid`, idB); err == nil {
		// restore B to a sane value for the rest of the test
		_, _ = pool.Exec(context.Background(), `UPDATE magpie_user_keys SET balance_cents = 500 WHERE account_id = $1::uuid`, idB)
	}
	conc := tradeCreateTransfer(t, env, tokenA, idB, 10, "race", "t9-"+suffix)
	if conc.status != http.StatusCreated {
		t.Fatalf("race create status = %d (body %s)", conc.status, conc.body)
	}
	concIntent := decode(t, conc.body)["intent"].(map[string]any)
	concID := concIntent["id"].(string)
	concSig := goldenKey.sign(t, concIntent["canonicalString"].(string))
	bodyJSON := mustJSON(t, map[string]any{"signature": concSig})
	type raceResult struct {
		status int
		code   string
	}
	results := make(chan raceResult, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req, err := http.NewRequest(http.MethodPost, env.server.URL+"/api/chat/trade/intents/"+concID+"/confirm", strings.NewReader(bodyJSON))
			if err != nil {
				results <- raceResult{status: -1}
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+tokenA)
			resp, err := env.client.Do(req)
			if err != nil {
				results <- raceResult{status: -2}
				return
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			var parsed map[string]any
			_ = json.Unmarshal(raw, &parsed)
			code, _ := parsed["code"].(string)
			results <- raceResult{status: resp.StatusCode, code: code}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	var wins, conflicts int
	for res := range results {
		switch res.status {
		case http.StatusOK:
			wins++
		case http.StatusConflict:
			conflicts++
			if res.code != "E_TRADE_INVALID_STATE" {
				t.Errorf("race loser code = %q, want E_TRADE_INVALID_STATE", res.code)
			}
		default:
			t.Errorf("race unexpected status = %d code=%q", res.status, res.code)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("concurrent confirm wins=%d conflicts=%d, want 1/1", wins, conflicts)
	}
	if got := tradeBalance(t, pool, idA); got != 40 {
		t.Errorf("balance A after race = %d, want 40 (single deduction 50-10)", got)
	}
	if got := tradeBalance(t, pool, idB); got != 510 {
		t.Errorf("balance B after race = %d, want 510 (500+10)", got)
	}
}

// TestTradePointsAdminAPI covers the admin-only points endpoints: 401 anonymous,
// 403 normal users, real data for admins (accounts/transactions/stats), and the
// CLIENT unused import guard via direct sqlc sanity.
func TestTradePointsAdminAPI(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	env, adminEnv, fake := tradeTestEnv(t, pool, suffix)
	goldenKey := goldenTradeKey(t)

	// Anonymous -> 401 (cookie session middleware).
	if res := env.do(t, http.MethodGet, "/api/apps/points/stats", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous points stats status = %d, want 401", res.status)
	}

	// Normal user (cookie login) -> 403 on all three endpoints.
	plainName := "ptusr" + suffix
	plainPassword := "points user password 123"
	seedAccount(t, pool, accountSeed{Username: plainName, Password: plainPassword})
	loginOK(t, env, plainName, plainPassword)
	for _, path := range []string{"/api/apps/points/accounts", "/api/apps/points/transactions", "/api/apps/points/stats"} {
		res := env.do(t, http.MethodGet, path, "", nil)
		if res.status != http.StatusForbidden {
			t.Errorf("non-admin %s status = %d, want 403 (body %s)", path, res.status, res.body)
		}
	}

	// Seed two bound chat users, register keys, complete one transfer (120).
	userA := "pnta" + suffix
	userB := "pntb" + suffix
	idA, tokenA := tradeSeedBoundUser(t, env, pool, fake, userA, 500)
	idB, tokenB := tradeSeedBoundUser(t, env, pool, fake, userB, 0)
	_ = tokenB
	tradeRegisterKey(t, env, tokenA, goldenKey)
	tradeRegisterKey(t, env, tokenB, newTradeTestKey(t))
	create := tradeCreateTransfer(t, env, tokenA, idB, 120, "admin-check", "adm-"+suffix)
	if create.status != http.StatusCreated {
		t.Fatalf("admin fixture transfer status = %d (body %s)", create.status, create.body)
	}
	intent := decode(t, create.body)["intent"].(map[string]any)
	confirm := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intent["id"].(string)+"/confirm", mustJSON(t, map[string]any{
		"signature": goldenKey.sign(t, intent["canonicalString"].(string)),
	}), tradeAuthHeaders(tokenA))
	if confirm.status != http.StatusOK {
		t.Fatalf("admin fixture confirm status = %d (body %s)", confirm.status, confirm.body)
	}

	// Accounts list with search finds user A with balance 380, key registered,
	// transferred out 120, transactionCount 1.
	accountsRes := adminEnv.do(t, http.MethodGet, "/api/apps/points/accounts?q="+url.QueryEscape(userA), "", nil)
	if accountsRes.status != http.StatusOK {
		t.Fatalf("admin accounts status = %d (body %s)", accountsRes.status, accountsRes.body)
	}
	accountsBody := decode(t, accountsRes.body)
	if accountsBody["total"] != float64(1) || accountsBody["page"] != float64(1) || accountsBody["pageSize"] != float64(20) {
		t.Errorf("accounts pagination = total %v page %v pageSize %v", accountsBody["total"], accountsBody["page"], accountsBody["pageSize"])
	}
	items := accountsBody["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("accounts items = %v", items)
	}
	accA := items[0].(map[string]any)
	if accA["accountId"] != idA || accA["username"] != userA || accA["balanceCents"] != float64(380) ||
		accA["keyRegistered"] != true || accA["keyFingerprint"] == "" ||
		accA["transferredOutCents"] != float64(120) || accA["transferredInCents"] != float64(0) ||
		accA["transactionCount"] != float64(1) || accA["groupKey"] != "normal" || accA["groupName"] != "普通组" {
		t.Errorf("account A = %v", accA)
	}
	// An account bound to Magpie but WITHOUT a registered trade key must show
	// keyRegistered=false and empty keyFingerprint (distinct from Magpie bound).
	boundOnlyName := "ptnk" + suffix
	boundOnlyID, _ := tradeSeedBoundUser(t, env, pool, fake, boundOnlyName, 0)
	boundOnlyRes := adminEnv.do(t, http.MethodGet, "/api/apps/points/accounts?q="+url.QueryEscape(boundOnlyName), "", nil)
	if boundOnlyRes.status != http.StatusOK {
		t.Fatalf("bound-only account query status = %d (body %s)", boundOnlyRes.status, boundOnlyRes.body)
	}
	boundOnlyItems := decode(t, boundOnlyRes.body)["items"].([]any)
	if len(boundOnlyItems) != 1 {
		t.Fatalf("bound-only account items = %v", boundOnlyItems)
	}
	boundOnly := boundOnlyItems[0].(map[string]any)
	if boundOnly["accountId"] != boundOnlyID || boundOnly["keyRegistered"] != false || boundOnly["keyFingerprint"] != "" {
		t.Errorf("bound-only account = %v, want keyRegistered=false keyFingerprint=\"\"", boundOnly)
	}
	if boundOnly["balanceCents"] != float64(0) {
		t.Errorf("bound-only balance = %v, want 0", boundOnly["balanceCents"])
	}
	// Registering a key flips keyRegistered to true with a non-empty fingerprint.
	tradeRegisterKey(t, env, chatLoginForAccount(t, env, boundOnlyID), newTradeTestKey(t))
	boundKeyRes := adminEnv.do(t, http.MethodGet, "/api/apps/points/accounts?q="+url.QueryEscape(boundOnlyName), "", nil)
	if items := decode(t, boundKeyRes.body)["items"].([]any); len(items) != 1 {
		t.Fatalf("bound-key account items = %v", items)
	} else if acc := items[0].(map[string]any); acc["keyRegistered"] != true || acc["keyFingerprint"] == "" {
		t.Errorf("bound-key account = %v, want keyRegistered=true non-empty fingerprint", acc)
	}

	// PageSize=1 with page=1 and page=2 paginate over the full list without overlap.
	page1 := adminEnv.do(t, http.MethodGet, "/api/apps/points/accounts?pageSize=1&page=1", "", nil)
	page2 := adminEnv.do(t, http.MethodGet, "/api/apps/points/accounts?pageSize=1&page=2", "", nil)
	if page1.status != http.StatusOK || page2.status != http.StatusOK {
		t.Fatalf("paged accounts status = %d / %d", page1.status, page2.status)
	}
	p1 := decode(t, page1.body)
	p2 := decode(t, page2.body)
	if len(p1["items"].([]any)) != 1 || len(p2["items"].([]any)) != 1 {
		t.Fatalf("paged items sizes = %v / %v", p1["items"], p2["items"])
	}
	if p1["items"].([]any)[0].(map[string]any)["accountId"] == p2["items"].([]any)[0].(map[string]any)["accountId"] {
		t.Errorf("page1 and page2 returned the same account")
	}

	// Transactions list filtered by type/status/q.
	txRes := adminEnv.do(t, http.MethodGet, "/api/apps/points/transactions?type=transfer&status=completed&q="+url.QueryEscape(userA), "", nil)
	if txRes.status != http.StatusOK {
		t.Fatalf("admin transactions status = %d (body %s)", txRes.status, txRes.body)
	}
	txBody := decode(t, txRes.body)
	if txBody["total"] != float64(1) {
		t.Errorf("transactions total = %v, want 1", txBody["total"])
	}
	txItems := txBody["items"].([]any)
	if len(txItems) != 1 {
		t.Fatalf("transactions items = %v", txItems)
	}
	tx := txItems[0].(map[string]any)
	if tx["id"] != intent["id"] || tx["kind"] != "transfer" || tx["status"] != "completed" ||
		tx["fromAccountId"] != idA || tx["toAccountId"] != idB || tx["amountCents"] != float64(120) ||
		tx["fromUsername"] != userA || tx["toUsername"] != userB || tx["memo"] != "admin-check" || tx["completedAt"] == nil {
		t.Errorf("transaction item = %v", tx)
	}
	// Invalid type/status -> 400; payment filter yields zero for this transfer.
	if res := adminEnv.do(t, http.MethodGet, "/api/apps/points/transactions?type=bogus", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("invalid type status = %d, want 400", res.status)
	}
	if res := adminEnv.do(t, http.MethodGet, "/api/apps/points/transactions?type=payment&q="+url.QueryEscape(userA), "", nil); res.status != http.StatusOK || decode(t, res.body)["total"] != float64(0) {
		t.Errorf("payment filter result = %d %s", res.status, res.body)
	}

	// Stats: seeded transfer moves 120 in/out, 1 transaction, 0 pending orders.
	statsRes := adminEnv.do(t, http.MethodGet, "/api/apps/points/stats", "", nil)
	if statsRes.status != http.StatusOK {
		t.Fatalf("admin stats status = %d (body %s)", statsRes.status, statsRes.body)
	}
	stats := decode(t, statsRes.body)
	for _, field := range []string{
		"accountsTotal", "accountsBound", "totalPointsCents", "transferredInCents",
		"transferredOutCents", "transactionsTotal", "pendingIntents", "ordersPaid", "ordersDelivered",
	} {
		if _, ok := stats[field]; !ok {
			t.Errorf("stats missing field %q: %s", field, statsRes.body)
		}
	}
	if stats["transferredInCents"].(float64) < 120 || stats["transferredOutCents"].(float64) < 120 {
		t.Errorf("stats transferred in/out = %v/%v, want >= 120", stats["transferredInCents"], stats["transferredOutCents"])
	}
	if stats["transactionsTotal"].(float64) < 1 {
		t.Errorf("stats transactionsTotal = %v, want >= 1", stats["transactionsTotal"])
	}
	if stats["accountsBound"].(float64) < 2 {
		t.Errorf("stats accountsBound = %v, want >= 2", stats["accountsBound"])
	}
	// SQL sanity: the stats projection equals a direct count.
	var bound int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM magpie_user_keys`).Scan(&bound); err != nil {
		t.Fatalf("count magpie bindings: %v", err)
	}
	if int(stats["accountsBound"].(float64)) != bound {
		t.Errorf("stats accountsBound = %v, want %d", stats["accountsBound"], bound)
	}
}

// TestTradeChatCORSPreflight verifies chat-origin CORS for the new methods
// (PUT/PATCH/DELETE) and the Last-Event-Id request header on SSE.
func TestTradeChatCORSPreflight(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	env, _, fake := tradeTestEnv(t, pool, suffix)
	_ = fake

	origin := "https://chat.fde2e.com"
	cases := []struct {
		method string
		path   string
		header string
	}{
		{"PUT", "/api/chat/trade/key", "Content-Type, Authorization"},
		{"PATCH", "/api/chat/trade/products/" + randomUUIDv7Style(t), "Content-Type, Authorization"},
		{"DELETE", "/api/chat/events/subscriptions/sub-1", "Authorization"},
		{"GET", "/api/chat/events/stream", "Accept, Authorization, Last-Event-Id"},
	}
	for _, tc := range cases {
		res := env.doAnon(t, http.MethodOptions, tc.path, "", map[string]string{
			"Origin":                         origin,
			"Access-Control-Request-Method":  tc.method,
			"Access-Control-Request-Headers": tc.header,
		})
		if res.status != http.StatusNoContent {
			t.Errorf("%s %s preflight status = %d, want 204 (body %s)", tc.method, tc.path, res.status, res.body)
			continue
		}
		if got := res.header.Get("Access-Control-Allow-Origin"); got != origin {
			t.Errorf("%s %s ACAO = %q, want %q", tc.method, tc.path, got, origin)
		}
		methods := res.header.Get("Access-Control-Allow-Methods")
		for _, want := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
			if !strings.Contains(methods, want) {
				t.Errorf("%s %s allow-methods %q missing %s", tc.method, tc.path, methods, want)
			}
		}
		headers := res.header.Get("Access-Control-Allow-Headers")
		if !strings.Contains(headers, "Last-Event-Id") || !strings.Contains(headers, "Authorization") {
			t.Errorf("%s %s allow-headers = %q, want Last-Event-Id + Authorization", tc.method, tc.path, headers)
		}
	}
	// Unknown origin gets no ACAO.
	res := env.doAnon(t, http.MethodOptions, "/api/chat/trade/key", "", map[string]string{
		"Origin":                        "https://evil.example",
		"Access-Control-Request-Method": "PUT",
	})
	if res.status != http.StatusNoContent {
		t.Errorf("unknown origin preflight status = %d, want 204", res.status)
	}
	if got := res.header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("unknown origin ACAO = %q, want empty", got)
	}
}

// tradeOpenSSE opens a chat event stream and returns the response plus a frame
// reader. The caller must close the response body.
func tradeOpenSSE(t *testing.T, env *testEnv, token string, headers map[string]string, query url.Values) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, sseURL(env.server.URL+"/api/chat/events/stream", query), nil)
	if err != nil {
		t.Fatalf("build sse request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("open trade sse: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("trade sse status = %d, body %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Errorf("trade sse Content-Type = %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("trade sse Cache-Control = %q, want no-cache", got)
	}
	if got := resp.Header.Get("X-Accel-Buffering"); got != "no" {
		t.Errorf("trade sse X-Accel-Buffering = %q, want no", got)
	}
	return resp
}

type tradeSSEFrame struct {
	Event string
	ID    string
	Data  map[string]any
	// RawData is the exact data text as received on the wire (all `data:`
	// lines joined with LF per the SSE spec, before JSON decoding). Tests use
	// it to assert wire-level escaping / byte-exact pass-through.
	RawData string
}

// tradeReadSSEEvent reads frames until one with the wanted event name arrives
// (heartbeats/comments are skipped). A nil want returns the next data frame.
func tradeReadSSEEvent(t *testing.T, scanner *bufio.Scanner, want string) tradeSSEFrame {
	t.Helper()
	var event, id string
	var data []string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if len(data) > 0 {
				rawData := strings.Join(data, "\n")
				frame := tradeSSEFrame{Event: event, ID: id, RawData: rawData}
				if err := json.Unmarshal([]byte(rawData), &frame.Data); err != nil {
					t.Fatalf("decode trade sse frame: %v (raw=%q)", err, rawData)
				}
				event, id, data = "", "", nil
				if want == "" || frame.Event == want {
					return frame
				}
				continue
			}
			event, id, data = "", "", nil
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "id":
			id = value
		case "data":
			data = append(data, value)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read trade sse: %v", err)
	}
	t.Fatalf("trade sse stream ended while waiting for event %q", want)
	return tradeSSEFrame{}
}

// tradeReadUntil reads frames until pred matches (up to max frames); it fails
// the test if the stream ends first.
func tradeReadUntil(t *testing.T, scanner *bufio.Scanner, pred func(tradeSSEFrame) bool, max int) tradeSSEFrame {
	t.Helper()
	var event, id string
	var data []string
	seen := 0
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if len(data) > 0 {
				rawData := strings.Join(data, "\n")
				frame := tradeSSEFrame{Event: event, ID: id, RawData: rawData}
				if err := json.Unmarshal([]byte(rawData), &frame.Data); err != nil {
					t.Fatalf("decode trade sse frame: %v (raw=%q)", err, rawData)
				}
				event, id, data = "", "", nil
				seen++
				if frame.Event == "trade-event" && pred(frame) {
					return frame
				}
				if seen > max {
					t.Fatalf("no matching trade-event frame within %d frames", max)
				}
				continue
			}
			event, id, data = "", "", nil
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "id":
			id = value
		case "data":
			data = append(data, value)
		}
	}
	t.Fatalf("trade sse stream ended while waiting for matching event")
	return tradeSSEFrame{}
}

func tradeNewScanner(resp *http.Response) *bufio.Scanner {
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	return scanner
}

// TestTradeConfirmRefreshesMagpieUsageCache pins H1b for trade settlement:
// confirm updates used_cents/remaining_cents/usage_synced_at immediately from
// the Magpie write response while holding the same binding lock.
func TestTradeConfirmRefreshesMagpieUsageCache(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	env, _, fake := tradeTestEnv(t, pool, suffix)
	keyA := newTradeTestKey(t)
	keyB := newTradeTestKey(t)

	userA := "trcacha" + suffix
	userB := "trcachb" + suffix
	idA, tokenA := tradeSeedBoundUser(t, env, pool, fake, userA, 500)
	idB, tokenB := tradeSeedBoundUser(t, env, pool, fake, userB, 0)
	// Make the fake gateway report usage for A's key.
	fake.mu.Lock()
	for i := range fake.keys {
		if fake.keys[i].ID == "mk-"+userA {
			fake.keys[i].Used = &fakeMagpieUsed{Period: "total", Cost: 1.23, CostLimit: 5, CostLeft: 3.77}
		}
		if fake.keys[i].ID == "mk-"+userB {
			fake.keys[i].Used = &fakeMagpieUsed{Period: "total", Cost: 0.4, CostLimit: 0.0001, CostLeft: 0}
		}
	}
	fake.mu.Unlock()
	tradeRegisterKey(t, env, tokenA, keyA)
	tradeRegisterKey(t, env, tokenB, keyB)

	created := tradeCreateTransfer(t, env, tokenA, idB, 100, "", "cache-"+suffix)
	if created.status != http.StatusCreated {
		t.Fatalf("cache transfer create status = %d (body %s)", created.status, created.body)
	}
	intent := decode(t, created.body)["intent"].(map[string]any)
	sig := keyA.sign(t, intent["canonicalString"].(string))
	confirm := env.doAnon(t, http.MethodPost, "/api/chat/trade/intents/"+intent["id"].(string)+"/confirm", mustJSON(t, map[string]any{
		"signature": sig,
	}), tradeAuthHeaders(tokenA))
	if confirm.status != http.StatusOK {
		t.Fatalf("cache transfer confirm status = %d (body %s)", confirm.status, confirm.body)
	}

	// Sender: new cap 400 cents; Magpie used stays 1.23 so remaining is 4.00-1.23=2.77.
	var usedA, remainingA int
	var syncedA *time.Time
	if err := pool.QueryRow(context.Background(),
		`SELECT used_cents, remaining_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`, idA,
	).Scan(&usedA, &remainingA, &syncedA); err != nil {
		t.Fatalf("read sender cache: %v", err)
	}
	if usedA != 123 || remainingA != 277 || syncedA == nil {
		t.Errorf("sender cache = used:%d remaining:%d synced:%v, want 123/277/non-null", usedA, remainingA, syncedA)
	}
	// Recipient: new cap 100 cents; Magpie used stays 0.40 so remaining is 0.60.
	var usedB, remainingB int
	var syncedB *time.Time
	if err := pool.QueryRow(context.Background(),
		`SELECT used_cents, remaining_cents, usage_synced_at FROM magpie_user_keys WHERE account_id = $1::uuid`, idB,
	).Scan(&usedB, &remainingB, &syncedB); err != nil {
		t.Fatalf("read recipient cache: %v", err)
	}
	if usedB != 40 || remainingB != 60 || syncedB == nil {
		t.Errorf("recipient cache = used:%d remaining:%d synced:%v, want 40/60/non-null", usedB, remainingB, syncedB)
	}
}
