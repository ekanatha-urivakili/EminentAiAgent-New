# Pictures and GIFs

Set up the engines once: `bash host/engines.sh` for pictures, `bash host/engines.sh video` for GIFs and videos, then `./.start.sh --build`.

## Which command

| You want | Type | Attach |
| --- | --- | --- |
| A picture from a description | `/generate-image a calm lake at dawn, watercolor` | nothing |
| Several pictures | `/generate-image 4 images of city landmarks at night` | nothing |
| New pictures **in the look of an example** | `/style-images 4 images of city landmarks` | 1 to 4 examples |
| A looping GIF | `/generate-gifs a paper boat rocking on gentle waves` | nothing |
| GIFs in the look of an example | `/generate-gifs 2 GIFs of a cat waving` | 1 to 4 examples |
| A change to your photo | `/generate-image make the background a beach` | the photo |
| The **same content** in another theme | `/remix-images 5 images, retro travel poster` | 1 to 4 pictures, or a link |

`/generate-image a fox in this style`, with a picture attached, does the same as `/style-images`.

## How many

Put the number in front: "4 images of …", "three pictures of …", "2 GIFs of …". Without a number you get one. The limits are 6 pictures and 3 GIFs for each message. All pictures of a message share one style, and each result appears as soon as it is ready. **Stop** keeps the ones that are done.

A number that describes the scene ("three boats") does not make more pictures.

## Matching the style of an example

1. Attach 1 to 4 pictures that show the look.
2. Type `/style-images`, then **only what to draw**: `/style-images 3 images of a mountain village`. Do not describe the style.

The chat model looks at the examples and describes their medium, palette, light, lines, texture and mood. That text goes to FLUX.2 Klein, Z-Image Turbo or the GIF model together with your subject. The reply ends with the text that was used, so you can correct it, or paste it after any `/generate-image` prompt to get the same look without the example.

The model in the chat menu must be able to see pictures. `qwen3.5:4b` can. MedGemma would also work, but it is trained on medical pictures, needs more memory, and would push the chat model out of it, so there is no reason to prefer it here.

### Why the example itself is not sent to the image model

We tried the prompt "a red bicycle leaning against a bakery window" with a paper-cut picture as the example, on FLUX.2 Klein:

| Sent to FLUX | Result |
| --- | --- |
| The style as text | Matches the look |
| The example picture only | A plain photo: the style was ignored |
| Both | No better than the text, and slower |

The text also works with Z-Image Turbo and with the GIF model, which accept no example picture, and nothing of the example's content, faces or logos is copied. This was one prompt and one example, so it shows a clear direction and is not a benchmark.

The GIF model is small and follows a style more loosely than the picture models.

If the look is off, write the correction after the subject: `/style-images a harbour, with thicker black outlines`. To copy a very specific style exactly you would need to train a LoRA, which this app does not do.

## Writing a good GIF prompt

- Name one subject and **one simple movement that can repeat**: rocking, waving, drifting, flickering.
- Say what stands still: "fixed camera", "still background".
- Avoid readable text, several people and changes of scene.
- Prefer objects and landscapes. The model is small, and bodies of animals and people often come out distorted, more so together with a strong style. Ask for 2 or 3 and keep the best.

A GIF is 480 × 480, about 2 seconds, and loops without a jump. It is made from a Wan 2.1 clip and stays below 6 MB. On an M2 Pro with 16 GB the first one takes a little over a minute. Keep the page open.

## Post the result

Open a picture and press **Post**. See [Post with Buffer](buffer.md).
