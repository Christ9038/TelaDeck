---
name: teladeck-image
description: Make and edit still pictures on the TelaDeck server. Ideogram 4.6 for text in pictures, posters, logos and edits of one picture, or fusing two or three pictures; MiniMax H3 image models for photographic stills and very large pictures; stills from references. Use for any request that ends in a PNG, JPG or WebP.
---

# Pictures

Hub rules and the helper are in the `teladeck` skill. All recipes below are `params` of a `render` job (`python3 teladeck.py job '<json>'`), validated by the repository's tests.

## Ideogram 4.6 (the default for pictures)

Fast (about 5 to 15 s), good at readable text and layouts. Non-commercial licence. Needs `ideogram_4.6_int8_convrot.safetensors`, `qwen3vl_8b_int8_convrot.safetensors` and `flux2-vae.safetensors` on the server (`status` lists checkpoints; downloads are in `teladeck-admin`, gated on Hugging Face, so use the ModelScope source).

The helper does the three common cases:

```bash
python3 teladeck.py image "A poster reading \"MILANO DESIGN WEEK\" in bold black type on cream paper" --size 1024x1536
python3 teladeck.py image "Change the sky to a purple night, keep the building and the text" --ref photo.png
python3 teladeck.py image "The woman from the first image wearing the coat from the second image" --ref a.png --ref b.png --size 1024x1280
```

| Mode | Parameters |
|---|---|
| New picture | `size` (default 1024x1024). Sides multiples of 32, at most 4096x4096 (16.7 MP). 2048x2048 works with the same 12 steps. |
| Edit one picture | one `ref`, no `size` (the output keeps the picture's size). The untouched background is kept pixel for pixel (`snapback` on). `--no-keep-background` sets `snapback` off to change the whole scene or the light. |
| Fuse 2 or 3 pictures | two or three `ref` plus `size` plus `snapback: "off"`, otherwise the first picture's background is pasted back. Say what to take from each in the prompt ("the woman from the first image"). |

```json render
{"checkpoint":"ideogram_4.6_int8_convrot.safetensors","steps":"12","format":"png","size":"1024x1536","seed":"-1","prompt":"A poster reading \"MILANO DESIGN WEEK\" in bold black type on cream paper, lots of white space."}
```

```json render
{"checkpoint":"ideogram_4.6_int8_convrot.safetensors","steps":"12","format":"png","seed":"-1","ref":["/server/uploads/photo.png"],"prompt":"Change the sky to a deep purple night with stars. Keep the building and the text unchanged."}
```

```json render
{"checkpoint":"ideogram_4.6_int8_convrot.safetensors","steps":"12","format":"png","size":"1024x1280","snapback":"off","seed":"-1","ref":["/server/uploads/a.png","/server/uploads/b.png"],"prompt":"The woman from the first image wearing the coat from the second image, standing in a sunlit courtyard."}
```

Ideogram rules: euler only, no negative prompt, `cfg` stays 1 (above 1 fails), 12 steps is the tuned value, `quant` `dit` only `int8` or `bf16`. Put exact visible text in double quotes and describe layout and light in plain sentences; for edits say what must stay unchanged.

Options tela documents for Ideogram: `vram-budget` (for example `"8gb"`) on smaller cards; `lora` (`file:1.0:fold`) for Ideogram LoRAs; `vae` to name another decoder in `vae/` (default `flux2-vae.safetensors`); the optional BF16 stack (`ideogram_4.6_bf16.safetensors` with `quant: ["dit=bf16","text=int8"]`, or `text=bf16` with the BF16 text encoder). Pictures larger than 4096x4096 are scaled down before encoding. tela also ships a preset named `ideogram4.6`; the explicit parameters above are what the tests use.

## MiniMax H3 pictures

Photographic or cinematic stills. Slower than Ideogram.

Still from the Ref2VA model, with or without reference pictures (`ref`, `<Picture 1>` in the prompt):

```json render
{"checkpoint":"minimax_h3_ref2va_pruned_int8_convrot.safetensors","quant":["dit=int8"],"lora":["pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:fold"],"format":"png","size":"1216x1664","seed":"-1","prompt":"A candid portrait of an elderly fisherman mending a net at golden hour, shallow depth of field."}
```

Large stills with the dedicated image model (up to 3552x4736, needs a lot of VRAM; the image VAE decodes tiled):

```json render
{"checkpoint":"minimax_h3_image_pruned_int8_convrot.safetensors","quant":["dit=int8"],"lora":["none"],"image-vae":"auto","format":"png","size":"3552x4736","seed":"-1","prompt":"A misty pine forest at dawn, a red fox in the foreground."}
```

Facts for H3 stills: `format` `png`, `jpg` or `webp` renders a single frame (`frames` is set for you). Sizes are `WxH` or `Nmp`. Reference pictures take a size suffix (`path:0.92mp`, `path:512x512`, `path:match`, `path:max`) and `:prompt` to use a picture only through the prompt. More than one picture, pins and keyframes work as in `teladeck-video`; a picture can also be a canvas to edit (see `teladeck-edit`).

## Picking

- Text, poster, logo, diagram, UI mock-up, quick iterations: Ideogram.
- Edit one picture and keep the rest: Ideogram with one `ref`.
- Realistic photo or a still that must match a video's look: H3 still.
- Poster-sized prints: H3 image model, large size, then optionally upscale (`teladeck-enhance`).
- Change only part of a picture: `teladeck-edit` (mask).

Covers (checked by tests): `feature:ideogram` `feature:t2i` `recipe:t2i` `recipe:hiRes`
